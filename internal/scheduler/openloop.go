package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Integrator optionally provides the exact planned record count over an interval.
type Integrator interface {
	RecordsBetween(from, to time.Duration) float64
}

// Clock supplies monotonic timestamps and cancellable waits.
type Clock interface {
	Now() time.Time
	WaitUntil(ctx context.Context, at time.Time) error
}

type timerClock struct {
	timer *time.Timer
}

func (c *timerClock) Now() time.Time { return time.Now() }

func (c *timerClock) WaitUntil(ctx context.Context, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wait := time.Until(at)
	if wait <= 0 {
		return nil
	}
	if c.timer == nil {
		c.timer = time.NewTimer(wait)
	} else {
		c.timer.Reset(wait)
	}
	select {
	case <-ctx.Done():
		c.timer.Stop()
		return ctx.Err()
	case <-c.timer.C:
		return nil
	}
}

// Settings sets the run length, scheduling granularity and maximum catch-up batch.
type Settings struct {
	Duration   time.Duration
	Resolution time.Duration
	MaxCatchup int
}

// Batch represents the admitted prefix of a planned interval. Skipped records
// still advance the planned sequence so gaps are observable.
type Batch struct {
	Sequence  uint64
	Timestamp time.Time
	Count     int
	Interval  time.Duration
}

// Tick accounts for a single scheduling interval or combined overdue interval.
type Tick struct {
	Planned  uint64
	Admitted int
	Missed   uint64
	Lag      time.Duration
}

// Submit admits records into a queue and can report partial admissions on error.
type Submit func(ctx context.Context, batch Batch) (admitted int, err error)

// Run executes a finite open-loop schedule. A nil clock uses a reusable real
// timer. A nil report disables per-tick reporting.
func Run(ctx context.Context, settings Settings, profile LoadProfile, clock Clock, submit Submit, report func(Tick)) error {
	if settings.Duration <= 0 || settings.Resolution <= 0 || settings.MaxCatchup <= 0 || profile == nil || submit == nil {
		return errors.New("invalid open-loop scheduler settings")
	}
	if clock == nil {
		clock = &timerClock{}
	}
	start := clock.Now()
	var previous time.Duration
	var sequence uint64
	var carry float64
	for previous < settings.Duration {
		toBoundary := settings.Resolution - previous%settings.Resolution
		target := previous + min(toBoundary, settings.Duration-previous)
		if err := clock.WaitUntil(ctx, start.Add(target)); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		elapsed := clock.Now().Sub(start)
		if elapsed < target {
			continue
		}
		end := min(elapsed, settings.Duration)
		records := plannedRecords(profile, previous, end)
		count := records + carry
		if records < 0 || math.IsNaN(count) || count >= math.Exp2(64) {
			return fmt.Errorf("invalid planned record count at %s", end)
		}
		whole := math.Floor(max(0, count))
		// Integral profiles can accumulate a tiny floating-point error across
		// ticks. Preserve it as signed carry when snapping near an integer.
		const roundoff = 1e-9
		if count-whole > 1-roundoff {
			whole++
		}
		planned := uint64(whole)
		if planned > math.MaxUint64-sequence {
			return errors.New("scheduler sequence overflow")
		}
		offer := int(min(planned, uint64(settings.MaxCatchup)))
		carry = count - whole

		var admitted int
		var err error
		if offer > 0 {
			admitted, err = submit(ctx, Batch{Sequence: sequence, Timestamp: start.Add(previous), Count: offer, Interval: end - previous})
			if admitted < 0 || admitted > offer {
				return errors.New("submit returned invalid admitted count")
			}
		}
		if report != nil {
			report(Tick{
				Planned: planned, Admitted: admitted,
				Missed: planned - uint64(admitted), Lag: elapsed - target,
			})
		}
		if err != nil {
			return err
		}
		sequence += planned
		previous = end
	}
	return nil
}

func plannedRecords(profile LoadProfile, from, to time.Duration) float64 {
	if integral, ok := profile.(Integrator); ok {
		return integral.RecordsBetween(from, to)
	}
	// Midpoint integration for plugin profiles without an analytic integral.
	// Match scheduler resolution to the shortest feature in such profiles.
	return profile.RateAt(from+(to-from)/2) * (to - from).Seconds()
}
