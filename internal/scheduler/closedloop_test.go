package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestClosedLoopReplenishesCompletedJobs(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	completed := make(chan struct{}, 2)
	admitted := make(chan Batch, 3)
	result := make(chan error, 1)
	var active atomic.Int32
	go func() {
		result <- RunClosedLoop(ctx, time.Hour, 2, 5, completed, func(_ context.Context, job Batch) (int, error) {
			if active.Add(1) > 2 {
				return 0, fmt.Errorf("too many active jobs")
			}
			admitted <- job
			return job.Count, nil
		}, nil)
	}()
	for i := range uint64(3) {
		select {
		case job := <-admitted:
			if job.Count != 5 || job.Sequence != i*5 {
				t.Fatalf("job=%+v", job)
			}
		case err := <-result:
			t.Fatalf("scheduler stopped before three admissions: %v", err)
		case <-ctx.Done():
			t.Fatal("scheduler did not replenish completed job")
		}
		if i == 1 {
			active.Add(-1)
			completed <- struct{}{}
		}
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("scheduler cancellation=%v", err)
	}
}
