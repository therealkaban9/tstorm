package traces

import (
	"reflect"
	"testing"
	"time"
)

func TestTopology(t *testing.T) {
	for _, name := range []string{"chain", "fanout", "balanced_tree", "random_tree"} {
		t.Run(name, func(t *testing.T) {
			options := Options{Seed: 5, Topology: name, MinDepth: 2, MaxDepth: 5, MinSpans: 3, MaxSpans: 12, MaxChildren: 4, Duration: 20 * time.Millisecond, ErrorRate: .1, Operations: []Operation{{"api", "GET /items"}, {"db", "SELECT"}}}
			g, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(123, 0)
			for sequence := range uint64(100) {
				a, b := g.Generate(nil, sequence, start), g.Generate(nil, sequence, start)
				if !reflect.DeepEqual(a, b) {
					t.Fatal("trace changed for the same sequence")
				}
				depth := verifyTree(t, a, options)
				if depth < options.MinDepth || depth > options.MaxDepth {
					t.Fatalf("depth=%d", depth)
				}
			}
			if g.Generate(nil, 0, start).ID == g.Generate(nil, 1, start).ID {
				t.Fatal("trace IDs collide")
			}
		})
	}
}

func verifyTree(t *testing.T, trace Trace, options Options) int {
	t.Helper()
	if len(trace.Spans) < options.MinSpans || len(trace.Spans) > options.MaxSpans {
		t.Fatalf("span count=%d", len(trace.Spans))
	}
	type seenSpan struct {
		span            Span
		depth, children int
	}
	seen := map[[8]byte]seenSpan{}
	maxDepth := 0
	for i, span := range trace.Spans {
		if _, ok := seen[span.ID]; ok || !span.End.After(span.Start) {
			t.Fatalf("invalid span %+v", span)
		}
		depth := 1
		if i > 0 {
			parent, ok := seen[span.ParentID]
			if !ok || span.Start.Before(parent.span.Start) || span.End.After(parent.span.End) {
				t.Fatalf("invalid parent %+v", span)
			}
			depth = parent.depth + 1
			parent.children++
			if parent.children > options.MaxChildren {
				t.Fatal("child limit exceeded")
			}
			seen[span.ParentID] = parent
		} else if span.ParentID != ([8]byte{}) {
			t.Fatal("root has a parent")
		}
		seen[span.ID] = seenSpan{span: span, depth: depth}
		maxDepth = max(maxDepth, depth)
	}
	return maxDepth
}

func FuzzTopology(f *testing.F) {
	f.Add(uint8(2), uint8(3), uint8(4), uint64(1))
	f.Fuzz(func(t *testing.T, depth, width, spans uint8, sequence uint64) {
		o := Options{Topology: "random_tree", MinDepth: 1, MaxDepth: int(depth)%10 + 1, MinSpans: 1, MaxSpans: int(spans) + 1,
			MaxChildren: int(width)%8 + 1, Duration: time.Second, Operations: []Operation{{"api", "GET /"}}}
		g, err := New(o)
		if err != nil {
			t.Fatal(err)
		}
		verifyTree(t, g.Generate(nil, sequence, time.Unix(1, 0)), o)
	})
}

func BenchmarkTraceGeneration(b *testing.B) {
	options := Options{Seed: 5, Topology: "random_tree", MinDepth: 4, MaxDepth: 8, MinSpans: 64, MaxSpans: 64, MaxChildren: 4, Duration: 20 * time.Millisecond, Operations: []Operation{{"api", "GET /items"}}}
	g, err := New(options)
	if err != nil {
		b.Fatal(err)
	}
	start := time.Unix(123, 0)
	var workspace Workspace
	var spans []Span
	var sequence uint64
	b.ReportAllocs()
	for b.Loop() {
		spans = workspace.Generate(g, spans[:0], sequence, start).Spans
		sequence++
	}
}
