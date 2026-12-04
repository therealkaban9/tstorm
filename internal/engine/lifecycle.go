package engine

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Shutdown reports items left in the work queue after the drain attempt.
type Shutdown struct {
	DroppedItems int
	DroppedBytes int64
	TimedOut     bool
}

// LifecycleHooks coordinate work intake and shutdown. Schedule returns after
// all producers stop. Flush runs only after workers finish and while the drain
// budget remains. Close always releases resources, even on a canceled context.
type LifecycleHooks struct {
	Schedule func(context.Context) error
	Flush    func(context.Context) error
	Close    func(context.Context) error
	Report   func(Shutdown, error) error
}

// RunLifecycle stops scheduling on parent cancellation or worker failure,
// drains accepted queued work under a separate timeout and finalizes the run.
// Handlers and hooks must return promptly when their contexts are canceled.
func RunLifecycle[T any](ctx context.Context, queue *Queue[T], handlers []Handler[T],
	drainTimeout time.Duration, hooks LifecycleHooks,
) (shutdown Shutdown, err error) {
	if queue == nil || len(handlers) == 0 || drainTimeout <= 0 || hooks.Schedule == nil {
		return shutdown, errors.New("invalid pipeline lifecycle settings")
	}
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()
	scheduleCtx, cancelSchedule := context.WithCancelCause(ctx)
	defer cancelSchedule(nil)
	if hooks.Report != nil {
		defer func() { err = errors.Join(err, hooks.Report(shutdown, err)) }()
	}
	done := make(chan error, 1)
	go func() {
		workerErr := RunWorkers(workCtx, queue, handlers)
		if workerErr != nil {
			cancelSchedule(workerErr)
		}
		done <- workerErr
	}()

	scheduleErr := hooks.Schedule(scheduleCtx)
	if scheduleErr == nil {
		scheduleErr = context.Cause(scheduleCtx)
	}
	queue.Close()
	drainCtx, cancelDrain := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancelDrain()
	stop := context.AfterFunc(drainCtx, cancelWork)
	defer stop()
	workerErr := <-done

	var flushErr, closeErr error
	if drainCtx.Err() == nil && hooks.Flush != nil {
		flushErr = hooks.Flush(drainCtx)
	}
	if hooks.Close != nil {
		closeErr = hooks.Close(drainCtx)
	}
	shutdown.DroppedItems, shutdown.DroppedBytes = queue.discard()
	shutdown.TimedOut = drainCtx.Err() != nil
	var drainErr error
	if shutdown.TimedOut {
		drainErr = fmt.Errorf("pipeline drain: %w", drainCtx.Err())
	}
	if workerErr != nil && (errors.Is(scheduleErr, workerErr) ||
		(errors.Is(scheduleErr, context.Canceled) && errors.Is(context.Cause(scheduleCtx), workerErr))) {
		scheduleErr = nil
	}
	err = errors.Join(scheduleErr, workerErr, flushErr, closeErr, drainErr)
	return shutdown, err
}

func (q *Queue[T]) discard() (items int, bytes int64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, bytes = q.count, q.bytes
	for q.count > 0 {
		q.remove()
	}
	if q.budget != nil {
		q.budget.adjust(-bytes)
	}
	return items, bytes
}
