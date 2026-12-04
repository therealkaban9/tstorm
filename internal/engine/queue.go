package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	ErrQueueClosed = errors.New("queue closed")
	ErrQueueFull   = errors.New("queue full")
	ErrQueueWeight = errors.New("entry weight must be positive and fit the queue")
	ErrQueueBudget = errors.New("shared queue byte budget exhausted")
)

type QueuePolicy string

const (
	Block      QueuePolicy = "block"
	DropNewest QueuePolicy = "drop_newest"
	DropOldest QueuePolicy = "drop_oldest"
	Fail       QueuePolicy = "fail"
)

// Admission reports both the fate of the incoming item and the evictions of
// older items. Dropped includes the incoming item for DropNewest.
type Admission struct {
	Accepted     bool
	Dropped      int
	DroppedBytes int64
}

type queueEntry[T any] struct {
	value  T
	weight int64
}

// Queue limits the number and total byte weight of retained items. The caller
// computes a stable weight and transfers ownership on a successful admission.
type Queue[T any] struct {
	mu        sync.Mutex
	readers   *sync.Cond
	writers   *sync.Cond
	ring      []queueEntry[T]
	policy    QueuePolicy
	limit     int64
	budget    *QueueBudget
	head      int
	count     int
	bytes     int64
	peakItems int
	peakBytes int64
	closed    bool
}

func NewQueue[T any](items int, bytes int64, policy QueuePolicy) (*Queue[T], error) {
	if items <= 0 || bytes <= 0 {
		return nil, errors.New("queue limits must be positive")
	}
	switch policy {
	case Block, DropNewest, DropOldest, Fail:
	default:
		return nil, fmt.Errorf("unknown queue policy %q", policy)
	}
	q := &Queue[T]{policy: policy, limit: bytes, ring: make([]queueEntry[T], items)}
	q.readers = sync.NewCond(&q.mu)
	q.writers = sync.NewCond(&q.mu)
	return q, nil
}

func (q *Queue[T]) fits(weight int64) bool {
	return q.count < len(q.ring) && weight <= q.limit-q.bytes
}

// Push optionally waits for admission when the configured policy is Block.
func (q *Queue[T]) Push(ctx context.Context, value T, weight int64) (Admission, error) {
	if weight <= 0 || weight > q.limit {
		return Admission{}, ErrQueueWeight
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return Admission{}, err
	}
	if q.closed {
		return Admission{}, ErrQueueClosed
	}
	var result Admission
	var evict int
	if !q.fits(weight) {
		switch q.policy {
		case Block:
			stop := wakeOnCancel(ctx, q.writers)
			defer stop()
			for !q.fits(weight) && !q.closed && ctx.Err() == nil {
				q.writers.Wait()
			}
			if err := ctx.Err(); err != nil {
				return Admission{}, err
			}
			if q.closed {
				return Admission{}, ErrQueueClosed
			}
		case DropNewest:
			return Admission{Dropped: 1, DroppedBytes: weight}, nil
		case DropOldest:
			for q.count-evict >= len(q.ring) || weight > q.limit-q.bytes+result.DroppedBytes {
				entry := q.ring[(q.head+evict)%len(q.ring)]
				evict++
				result.DroppedBytes += entry.weight
			}
		case Fail:
			return Admission{}, ErrQueueFull
		}
	}
	if q.budget != nil && !q.budget.adjust(weight-result.DroppedBytes) {
		return Admission{}, ErrQueueBudget
	}
	for range evict {
		q.remove()
	}
	result.Dropped = evict
	index := (q.head + q.count) % len(q.ring)
	q.ring[index] = queueEntry[T]{value: value, weight: weight}
	q.count++
	q.bytes += weight
	q.peakItems = max(q.peakItems, q.count)
	q.peakBytes = max(q.peakBytes, q.bytes)
	q.readers.Signal()
	result.Accepted = true
	return result, nil
}

// Pop waits for an item and returns io-style exhaustion as ok=false after Close
// and drain. Cancellation leaves queued entries available to another consumer.
func (q *Queue[T]) Pop(ctx context.Context) (value T, ok bool, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == 0 && !q.closed && ctx.Err() == nil {
		stop := wakeOnCancel(ctx, q.readers)
		defer stop()
		for q.count == 0 && !q.closed && ctx.Err() == nil {
			q.readers.Wait()
		}
	}
	if err := ctx.Err(); err != nil {
		return value, false, err
	}
	if q.count == 0 {
		return value, false, nil
	}
	entry := q.remove()
	if q.budget != nil {
		q.budget.adjust(-entry.weight)
	}
	if q.policy == Block {
		// Different item sizes may fit, so let all waiting writers recheck.
		q.writers.Broadcast()
	}
	return entry.value, true, nil
}

func (q *Queue[T]) remove() queueEntry[T] {
	entry := q.ring[q.head]
	q.ring[q.head] = queueEntry[T]{}
	q.head = (q.head + 1) % len(q.ring)
	q.count--
	q.bytes -= entry.weight
	return entry
}

// Depth returns a consistent snapshot of queued items and bytes.
func (q *Queue[T]) Depth() (items int, bytes int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.count, q.bytes
}

// HighWater returns the largest retained item count and byte weight.
func (q *Queue[T]) HighWater() (items int, bytes int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.peakItems, q.peakBytes
}

// Close stops admission and wakes both producers and consumers; items can still be drained.
func (q *Queue[T]) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.readers.Broadcast()
	q.writers.Broadcast()
}

func wakeOnCancel(ctx context.Context, cond *sync.Cond) func() bool {
	if ctx.Done() == nil {
		return func() bool { return true }
	}
	return context.AfterFunc(ctx, func() {
		cond.L.Lock()
		cond.Broadcast()
		cond.L.Unlock()
	})
}

// NewQueueWithBudget attaches a queue to a shared byte limit. Blocking queues
// need a separate admission mechanism that can wait across producers.
func NewQueueWithBudget[T any](items int, bytes int64, policy QueuePolicy, budget *QueueBudget) (*Queue[T], error) {
	if budget != nil && policy == Block {
		return nil, fmt.Errorf("blocking queues cannot share a nonblocking byte budget")
	}
	q, err := NewQueue[T](items, bytes, policy)
	if err != nil {
		return nil, err
	}
	q.budget = budget
	return q, nil
}
