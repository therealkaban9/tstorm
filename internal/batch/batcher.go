package batch

import (
	"context"
	"errors"
	"time"
)

var ErrOversized = errors.New("record exceeds the batch byte limit")

// Flush consumes a borrowed batch synchronously. An attempted flush always
// releases its records; a caller must account for failed delivery explicitly.
type Flush[T any] func(ctx context.Context, records []T) error

// Batcher is owned by a single worker. Feed its Deadline to the worker's timer
// so sparse batches also flush when no new record arrives.
type Batcher[T any] struct {
	items    []T
	maxItems int
	size     int64
	maxBytes int64
	interval time.Duration
	deadline time.Time
}

func New[T any](maxItems int, maxBytes int64, interval time.Duration) (*Batcher[T], error) {
	if maxItems <= 0 || maxBytes <= 0 || interval <= 0 {
		return nil, errors.New("batch item, byte and interval limits must be positive")
	}
	return &Batcher[T]{
		items: make([]T, 0, min(maxItems, 256)), maxItems: maxItems,
		maxBytes: maxBytes, interval: interval,
	}, nil
}

// Deadline returns zero when there is no batch pending.
func (b *Batcher[T]) Deadline() time.Time { return b.deadline }

// Add flushes a due or otherwise full batch before adding the incoming record.
// accepted reports whether the incoming record was consumed, including when
// the flush triggered by that record fails.
func (b *Batcher[T]) Add(ctx context.Context, now time.Time, record T, size int64, flush Flush[T]) (accepted bool, err error) {
	if size <= 0 || size > b.maxBytes {
		return false, ErrOversized
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(b.items) > 0 && (size > b.maxBytes-b.size || !now.Before(b.deadline)) {
		if err := b.Flush(ctx, flush); err != nil {
			return false, err
		}
	}
	if len(b.items) == 0 {
		b.deadline = now.Add(b.interval)
	}
	b.items = append(b.items, record)
	b.size += size
	if len(b.items) == b.maxItems || b.size == b.maxBytes {
		return true, b.Flush(ctx, flush)
	}
	return true, nil
}

// Flush sends all pending items and resets the batch even if delivery fails.
func (b *Batcher[T]) Flush(ctx context.Context, flush Flush[T]) error {
	if len(b.items) == 0 {
		return nil
	}
	err := flush(ctx, b.items)
	clear(b.items)
	b.items = b.items[:0]
	b.size = 0
	b.deadline = time.Time{}
	return err
}
