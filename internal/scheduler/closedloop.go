package scheduler

import (
	"context"
	"fmt"
	"math"
	"time"
)

// RunClosedLoop submits a bounded set of jobs and replaces one only when
// the worker completes it. When duration expires, the owner drains admitted work.
func RunClosedLoop(ctx context.Context, duration time.Duration, concurrency, batchItems int,
	completed <-chan struct{}, submit Submit, report func(Tick),
) error {
	if duration <= 0 || concurrency <= 0 || batchItems <= 0 || completed == nil || submit == nil {
		return fmt.Errorf("invalid closed-loop scheduler settings")
	}
	deadline := time.Now().Add(duration)
	intake, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	var sequence uint64
	for available := concurrency; ; {
		if intake.Err() != nil {
			return context.Cause(ctx)
		}
		if available == 0 {
			select {
			case <-intake.Done():
				return context.Cause(ctx)
			case _, ok := <-completed:
				if !ok {
					return fmt.Errorf("closed-loop completion stream closed during intake")
				}
				available++
			}
			continue
		}
		now := time.Now()
		if !now.Before(deadline) {
			return nil
		}
		if uint64(batchItems) > math.MaxUint64-sequence {
			return fmt.Errorf("closed-loop sequence exhausted")
		}
		batch := Batch{Sequence: sequence, Timestamp: now, Count: batchItems}
		admitted, err := submit(intake, batch)
		if admitted < 0 || admitted > batchItems {
			return fmt.Errorf("submit returned invalid admitted count")
		}
		if report != nil {
			report(Tick{Planned: uint64(batchItems), Admitted: admitted, Missed: uint64(batchItems - admitted)})
		}
		if err != nil {
			if intake.Err() != nil {
				return context.Cause(ctx)
			}
			return err
		}
		if admitted != batchItems {
			return fmt.Errorf("closed-loop admission rejected part of a batch")
		}
		sequence += uint64(batchItems)
		available--
	}
}
