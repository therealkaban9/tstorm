package traces

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"time"
)

type Span struct {
	ID          [8]byte
	ParentID    [8]byte
	Service     string
	Operation   string
	Start       time.Time
	End         time.Time
	Failed      bool
	Events      uint8
	LinkTraceID [16]byte
}

type Trace struct {
	ID    [16]byte
	Spans []Span
}

type Operation struct {
	Service string
	Name    string
}

type Options struct {
	IDPrefix             uint64
	Seed                 uint64
	Topology             string
	MinDepth, MaxDepth   int
	MinSpans, MaxSpans   int
	MaxChildren          int
	Duration             time.Duration
	ErrorRate            float64
	MinEvents, MaxEvents int
	LinkProbability      float64
	Operations           []Operation
	Weights              []float64
}

// Generator produces deterministic traces independent of scheduling order.
type Generator struct {
	options Options
	cutoffs []float64
}

func New(options Options) (Generator, error) {
	o := options
	if o.MinSpans <= 0 || o.MinDepth <= 0 || o.MaxDepth < o.MinDepth || o.MaxSpans < o.MinSpans ||
		o.MinDepth > o.MaxSpans || o.MaxDepth > 64 || o.MaxChildren <= 0 ||
		o.Duration/time.Duration(o.MaxDepth) < time.Nanosecond || !(o.ErrorRate >= 0 && o.ErrorRate <= 1) || len(o.Operations) == 0 {
		return Generator{}, fmt.Errorf("invalid trace topology, duration or operation set")
	}
	if o.MinEvents < 0 || o.MaxEvents < o.MinEvents || o.MaxEvents > 16 || !(o.LinkProbability >= 0 && o.LinkProbability <= 1) {
		return Generator{}, fmt.Errorf("invalid trace events or link probability")
	}
	switch o.Topology {
	case "chain":
		if max(o.MinDepth, o.MinSpans) > min(o.MaxDepth, o.MaxSpans) {
			return Generator{}, fmt.Errorf("chain depth must fit its span count")
		}
	case "fanout":
		o.MaxDepth = min(o.MaxDepth, 2)
		if o.MinDepth > o.MaxDepth {
			return Generator{}, fmt.Errorf("fanout depth exceeds two")
		}
	case "balanced_tree", "random_tree":
	default:
		return Generator{}, fmt.Errorf("unknown trace topology %q", o.Topology)
	}
	nodes, layer := 1, 1
	for d := 1; d < o.MaxDepth && nodes < o.MaxSpans; d++ {
		remaining := o.MaxSpans - nodes
		if layer > remaining/o.MaxChildren {
			nodes = o.MaxSpans
			break
		}
		layer *= o.MaxChildren
		nodes += layer
	}
	o.MaxSpans = min(o.MaxSpans, nodes)
	if o.MaxSpans < o.MinSpans {
		return Generator{}, fmt.Errorf("span bounds exceed topology capacity")
	}
	for _, op := range o.Operations {
		if op.Name == "" || op.Service == "" {
			return Generator{}, fmt.Errorf("trace operations require names and services")
		}
	}
	o.Operations = slices.Clone(o.Operations)
	var cutoffs []float64
	if len(o.Weights) > 0 {
		if len(o.Weights) != len(o.Operations) {
			return Generator{}, fmt.Errorf("each operation requires a weight")
		}
		total := 0.0
		for _, w := range o.Weights {
			total += w
			if !(w > 0) || math.IsInf(total, 0) {
				return Generator{}, fmt.Errorf("invalid operation weight")
			}
			cutoffs = append(cutoffs, total)
		}
	}
	return Generator{options: o, cutoffs: cutoffs}, nil
}

type node struct {
	parent, depth, children int
}

// Generate fills dst with a root-first trace. The caller owns dst and may reuse it.
func (g Generator) Generate(dst []Span, sequence uint64, start time.Time) Trace {
	var workspace Workspace
	return workspace.Generate(g, dst, sequence, start)
}

// Workspace reuses the topology buffers and is owned by a single worker.
type Workspace struct {
	nodes    []node
	eligible []int
}

func (w *Workspace) Generate(g Generator, dst []Span, sequence uint64, start time.Time) Trace {
	o := g.options
	rng := rand.New(rand.NewPCG(o.Seed, sequence))
	minSpans := max(o.MinSpans, o.MinDepth)
	maxSpans := o.MaxSpans
	if o.Topology == "chain" {
		maxSpans = min(maxSpans, o.MaxDepth)
	}
	count := minSpans + rng.IntN(maxSpans-minSpans+1)
	var trace Trace
	// Sequence is unique inside a seeded scenario. The prefix stays nonzero.
	prefix := o.IDPrefix
	if prefix == 0 {
		prefix = max(o.Seed, 1)
	}
	binary.BigEndian.PutUint64(trace.ID[:8], prefix)
	binary.BigEndian.PutUint64(trace.ID[8:], sequence)
	w.nodes = slices.Grow(w.nodes[:0], count)[:count]
	clear(w.nodes)
	nodes := w.nodes
	nodes[0] = node{parent: -1, depth: 1}
	eligible := slices.Grow(w.eligible[:0], count)
	head := 0
	if o.MaxDepth > 1 {
		eligible = append(eligible, 0)
	}
	for i := 1; i < count; i++ {
		pick := head
		if o.Topology == "random_tree" && i >= o.MinDepth {
			pick = head + rng.IntN(len(eligible)-head)
		}
		parent := eligible[pick]
		if i < o.MinDepth || o.Topology == "chain" {
			parent = i - 1
			pick = len(eligible) - 1
		}
		nodes[parent].children++
		if nodes[parent].children == o.MaxChildren {
			if o.Topology == "random_tree" {
				eligible[pick] = eligible[len(eligible)-1]
				eligible = eligible[:len(eligible)-1]
			} else if pick == head {
				head++
			} else {
				eligible = eligible[:len(eligible)-1]
			}
		}
		nodes[i] = node{parent: parent, depth: nodes[parent].depth + 1}
		if nodes[i].depth < o.MaxDepth {
			eligible = append(eligible, i)
		}
	}
	w.eligible = eligible
	trace.Spans = slices.Grow(dst[:0], count)
	step := o.Duration / time.Duration(o.MaxDepth)
	var metadata *rand.Rand
	if o.MaxEvents > 0 || o.LinkProbability > 0 {
		metadata = rand.New(rand.NewPCG(o.Seed^0xca5a826395121157, sequence))
	}
	for i, n := range nodes {
		choice := 0
		if len(g.cutoffs) == 0 {
			choice = rng.IntN(len(o.Operations))
		} else {
			value := rng.Float64() * g.cutoffs[len(g.cutoffs)-1]
			choice = min(len(g.cutoffs)-1, sort.SearchFloat64s(g.cutoffs, value))
		}
		op := o.Operations[choice]
		offset := time.Duration(n.depth-1) * step / 2
		span := Span{Service: op.Service, Operation: op.Name, Start: start.Add(offset), End: start.Add(o.Duration - offset), Failed: rng.Float64() < o.ErrorRate}
		binary.BigEndian.PutUint64(span.ID[:], uint64(i)+1)
		if n.parent >= 0 {
			span.ParentID = trace.Spans[n.parent].ID
		}
		if o.MaxEvents > 0 {
			span.Events = uint8(o.MinEvents + metadata.IntN(o.MaxEvents-o.MinEvents+1))
		}
		if sequence > 0 && o.LinkProbability > 0 && metadata.Float64() < o.LinkProbability {
			span.LinkTraceID = trace.ID
			binary.BigEndian.PutUint64(span.LinkTraceID[8:], sequence-1)
		}
		trace.Spans = append(trace.Spans, span)
	}
	return trace
}
