package engine

import (
	"context"
	"fmt"
	"sync/atomic"
)

type QueueBudget struct {
	limit int64
	used  atomic.Int64
}

func (b *QueueBudget) adjust(delta int64) bool {
	for {
		current := b.used.Load()
		if delta > b.limit-current || delta < -current {
			return false
		}
		if b.used.CompareAndSwap(current, current+delta) {
			return true
		}
	}
}

// FanoutTarget configures an independent queue for one export worker group.
type FanoutTarget struct {
	Name   string
	Items  int
	Bytes  int64
	Policy QueuePolicy
}

// Delivery reports a single target's admission outcome, including evictions.
type Delivery struct {
	Target    string
	Admission Admission
	Err       error
}

type targetQueue[T any] struct {
	name string
	work *Queue[T]
}

// Fanout shares immutable batches between independent bounded queues. The byte
// budget conservatively reserves each copy, even when it shares backing data.
type Fanout[T any] struct {
	budget  QueueBudget
	targets []targetQueue[T]
	index   map[string]*Queue[T]
}

// NewFanout rejects blocking targets because waiting on one target would delay
// the others. All targets draw from the same declared queue byte budget.
func NewFanout[T any](maxBytes int64, targets []FanoutTarget) (*Fanout[T], error) {
	if maxBytes <= 0 || len(targets) == 0 {
		return nil, fmt.Errorf("fan-out requires targets and a positive shared byte limit")
	}
	f := &Fanout[T]{targets: make([]targetQueue[T], 0, len(targets)), index: make(map[string]*Queue[T], len(targets))}
	f.budget.limit = maxBytes
	for _, target := range targets {
		if target.Name == "" || f.index[target.Name] != nil || target.Policy == Block {
			return nil, fmt.Errorf("invalid, duplicate or blocking fan-out target %q", target.Name)
		}
		queue, err := NewQueue[T](target.Items, target.Bytes, target.Policy)
		if err != nil {
			return nil, fmt.Errorf("fan-out target %q: %w", target.Name, err)
		}
		queue.budget = &f.budget
		f.targets = append(f.targets, targetQueue[T]{target.Name, queue})
		f.index[target.Name] = queue
	}
	return f, nil
}

// Publish offers a borrowed immutable value to each target without waiting for
// space. The caller must not mutate it after any successful admission.
func (f *Fanout[T]) Publish(ctx context.Context, value T, bytes int64, dst []Delivery) []Delivery {
	for _, target := range f.targets {
		admission, err := target.work.Push(ctx, value, bytes)
		dst = append(dst, Delivery{target.name, admission, err})
	}
	return dst
}

func (f *Fanout[T]) Queue(name string) (*Queue[T], bool) {
	q, ok := f.index[name]
	return q, ok
}

func (f *Fanout[T]) ReservedBytes() int64 { return f.budget.used.Load() }

// Close stops admission and lets consumers drain the independent queues.
func (f *Fanout[T]) Close() {
	for _, target := range f.targets {
		target.work.Close()
	}
}

// NewQueueBudget bounds the retained queued bytes across several queues.
func NewQueueBudget(maxBytes int64) (*QueueBudget, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("shared queue budget must be positive")
	}
	return &QueueBudget{limit: maxBytes}, nil
}

// Reserved returns the current byte reservation across attached queues.
func (b *QueueBudget) Reserved() int64 { return b.used.Load() }
