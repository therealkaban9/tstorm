package traces

import (
	"bytes"
	"testing"
	"time"
)

func TestOTLPSpanEventsAndLinks(t *testing.T) {
	options := Options{
		Seed: 17, Topology: "chain", MinDepth: 2, MaxDepth: 2, MinSpans: 2, MaxSpans: 2,
		MaxChildren: 1, Duration: time.Millisecond, Operations: []Operation{{Service: "example", Name: "operation"}},
		MinEvents: 2, MaxEvents: 2, LinkProbability: 1,
	}
	generator, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1, 0)
	first := generator.Generate(nil, 0, stamp)
	second := generator.Generate(nil, 1, stamp.Add(time.Millisecond))
	for _, span := range first.Spans {
		if span.LinkTraceID != ([16]byte{}) {
			t.Fatal("first trace should have no link")
		}
	}
	groups := AppendOTLP(nil, second)
	for _, span := range groups[0].ScopeSpans[0].Spans {
		if len(span.Events) != 2 || len(span.Links) != 1 {
			t.Fatalf("unexpected events or links: %v", span)
		}
		stamp := span.StartTimeUnixNano
		for _, event := range span.Events {
			if event.TimeUnixNano < stamp || event.TimeUnixNano > span.EndTimeUnixNano {
				t.Fatalf("event timestamp outside span or unordered: %v", span)
			}
			stamp = event.TimeUnixNano
		}
		if link := span.Links[0]; !bytes.Equal(link.TraceId, first.ID[:]) || !bytes.Equal(link.SpanId, first.Spans[0].ID[:]) {
			t.Fatalf("link does not reference previous root: %v", link)
		}
	}
}
