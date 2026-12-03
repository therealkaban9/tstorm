package scheduler

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type constantRate float64

func (r constantRate) RateAt(time.Duration) float64 { return float64(r) }

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) WaitUntil(ctx context.Context, at time.Time) error {
	if c.now.Before(at) {
		c.now = at
	}
	return ctx.Err()
}

func TestFractionalSchedule(t *testing.T) {
	clock := &fakeClock{}
	settings := Settings{Duration: time.Second, Resolution: 100 * time.Millisecond, MaxCatchup: 100}
	var sequences []uint64
	err := Run(t.Context(), settings, constantRate(5), clock, func(_ context.Context, batch Batch) (int, error) {
		sequences = append(sequences, batch.Sequence)
		return batch.Count, nil
	}, nil)
	if err != nil || !slices.Equal(sequences, []uint64{0, 1, 2, 3, 4}) {
		t.Fatalf("sequences = %v, error = %v", sequences, err)
	}
}

func TestSchedulerOverdueAndPartialAdmission(t *testing.T) {
	clock := &fakeClock{}
	start := clock.Now()
	settings := Settings{Duration: 450 * time.Millisecond, Resolution: 100 * time.Millisecond, MaxCatchup: 12}
	var ticks []Tick
	var sequences []uint64
	err := Run(t.Context(), settings, constantRate(100), clock, func(_ context.Context, batch Batch) (int, error) {
		sequences = append(sequences, batch.Sequence)
		if batch.Sequence == 0 {
			clock.now = start.Add(400 * time.Millisecond)
			return batch.Count - 1, nil
		}
		return batch.Count, nil
	}, func(tick Tick) { ticks = append(ticks, tick) })
	want := []Tick{
		{Planned: 10, Admitted: 9, Missed: 1},
		{Planned: 30, Admitted: 12, Missed: 18, Lag: 200 * time.Millisecond},
		{Planned: 5, Admitted: 5},
	}
	if err != nil || !slices.Equal(ticks, want) || !slices.Equal(sequences, []uint64{0, 10, 40}) {
		t.Fatalf("ticks = %+v, sequences = %v, err = %v", ticks, sequences, err)
	}
}

func TestSchedulerCancellationDuringSubmission(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var tick Tick
	err := Run(ctx, Settings{time.Second, time.Second, 100}, constantRate(20), &fakeClock{},
		func(_ context.Context, _ Batch) (int, error) {
			cancel()
			return 4, ctx.Err()
		}, func(result Tick) { tick = result })
	if !errors.Is(err, context.Canceled) || tick.Planned != 20 || tick.Admitted != 4 || tick.Missed != 16 {
		t.Fatalf("tick = %+v, err = %v", tick, err)
	}
}

func FuzzSchedule(f *testing.F) {
	f.Add(uint16(651), uint8(17), uint16(130))
	f.Fuzz(func(t *testing.T, rate uint16, step uint8, length uint16) {
		duration := time.Duration(length%2000+1) * time.Millisecond
		resolution := time.Duration(int(step)+1) * time.Millisecond
		var planned, admitted, missed uint64
		err := Run(t.Context(), Settings{duration, resolution, 12}, constantRate(rate), &fakeClock{},
			func(_ context.Context, batch Batch) (int, error) { return batch.Count, nil },
			func(tick Tick) {
				planned += tick.Planned
				admitted += uint64(tick.Admitted)
				missed += tick.Missed
			})
		if err != nil || admitted+missed != planned {
			t.Fatalf("planned=%d admitted=%d missed=%d err=%v", planned, admitted, missed, err)
		}
		expected := uint64(rate) * uint64(duration/time.Millisecond) / 1000
		if planned > expected || expected-planned > 1 {
			t.Fatalf("planned=%d expected approximately %d", planned, expected)
		}
	})
}

func BenchmarkOpenLoop(b *testing.B) {
	settings := Settings{time.Second, 10 * time.Millisecond, 100}
	ctx := b.Context()
	profile := constantRate(10_000)
	submit := func(_ context.Context, batch Batch) (int, error) { return batch.Count, nil }
	var clock fakeClock
	b.ReportAllocs()
	for b.Loop() {
		clock.now = time.Time{}
		if err := Run(ctx, settings, profile, &clock, submit, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(10_000*float64(b.N)/b.Elapsed().Seconds(), "planned_records/s")
}

func TestFractionalScheduleRoundoff(t *testing.T) {
	clock := &fakeClock{}
	settings := Settings{Duration: 100 * time.Millisecond, Resolution: 3 * time.Millisecond, MaxCatchup: 100}
	var planned uint64
	err := Run(t.Context(), settings, constantRate(1000), clock, func(_ context.Context, batch Batch) (int, error) {
		// Vary wake-up times so the rate is integrated over unequal intervals.
		clock.now = clock.now.Add(137 * time.Microsecond)
		return batch.Count, nil
	}, func(tick Tick) {
		planned += tick.Planned
	})
	if err != nil || planned != 100 {
		t.Fatalf("planned = %d, want 100, error = %v", planned, err)
	}
}
