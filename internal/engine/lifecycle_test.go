package engine

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestLifecycleDrainsAfterParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	q, err := NewQueue[int](4, 4, Block)
	if err != nil {
		t.Fatal(err)
	}
	var stages []string
	var records []int
	hooks := LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			for i := range 3 {
				if _, err := q.Push(ctx, i, 1); err != nil {
					return err
				}
			}
			cancel()
			return ctx.Err()
		},
		Flush: func(ctx context.Context) error {
			stages = append(stages, "flush")
			return ctx.Err()
		},
		Close: func(context.Context) error {
			stages = append(stages, "close")
			return nil
		},
		Report: func(_ Shutdown, err error) error {
			stages = append(stages, "report")
			if !errors.Is(err, context.Canceled) {
				t.Errorf("report error = %v", err)
			}
			return nil
		},
	}
	shutdown, err := RunLifecycle(ctx, q, []Handler[int]{func(_ context.Context, record int) error {
		records = append(records, record)
		return nil
	}}, time.Second, hooks)
	if !errors.Is(err, context.Canceled) || shutdown != (Shutdown{}) || !slices.Equal(records, []int{0, 1, 2}) ||
		!slices.Equal(stages, []string{"flush", "close", "report"}) {
		t.Fatalf("shutdown=%+v records=%v stages=%v err=%v", shutdown, records, stages, err)
	}
}

func TestLifecycleDrainTimeout(t *testing.T) {
	q, err := NewQueue[int](4, 32, Block)
	if err != nil {
		t.Fatal(err)
	}
	var closed bool
	started := make(chan struct{})
	shutdown, err := RunLifecycle(t.Context(), q, []Handler[int]{func(ctx context.Context, _ int) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}}, 15*time.Millisecond, LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			for i := range 3 {
				if _, err := q.Push(ctx, i, 8); err != nil {
					return err
				}
			}
			<-started
			return nil
		},
		Flush: func(context.Context) error {
			t.Error("flush executed after the drain deadline")
			return nil
		},
		Close: func(context.Context) error { closed = true; return nil },
	})
	if !errors.Is(err, context.DeadlineExceeded) || !shutdown.TimedOut || shutdown.DroppedItems != 2 ||
		shutdown.DroppedBytes != 16 || !closed {
		t.Fatalf("shutdown=%+v closed=%t err=%v", shutdown, closed, err)
	}
}
