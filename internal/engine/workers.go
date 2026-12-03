package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// Handler consumes one queued item synchronously. Each worker gets its own
// handler, which may keep scratch state between calls.
type Handler[T any] func(ctx context.Context, value T) error

// RunWorkers consumes a single queue with a fixed set of handlers. Closing the
// queue drains pending items. Canceling ctx or failing a handler stops the pool.
func RunWorkers[T any](ctx context.Context, queue *Queue[T], handlers []Handler[T]) error {
	if queue == nil || len(handlers) == 0 {
		return errors.New("worker pool requires a queue and at least one handler")
	}
	for i, handler := range handlers {
		if handler == nil {
			return fmt.Errorf("worker %d has no handler", i)
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var wg sync.WaitGroup
	for i, handle := range handlers {
		wg.Go(func() {
			for {
				value, ok, err := queue.Pop(ctx)
				if err != nil || !ok {
					return
				}
				if err := handle(ctx, value); err != nil {
					cancel(fmt.Errorf("worker %d: %w", i, err))
					return
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}
