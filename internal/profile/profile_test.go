package profile

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"tstorm/internal/scheduler"
)

func TestBasicProfiles(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Names(), []string{"composite", "constant", "ramp", "random", "sine", "soak", "spike", "staircase"}) {
		t.Fatalf("profile names = %v", r.Names())
	}
	tests := []struct {
		name    string
		options Options
		at      time.Duration
		rate    float64
		to      time.Duration
		records float64
	}{
		{"constant", Options{Rate: 42}, 0, 42, time.Second, 42},
		{"ramp", Options{Start: 10, End: 30, Duration: time.Second}, 500 * time.Millisecond, 20, 2 * time.Second, 50},
		{"ramp", Options{Start: 30, End: 10, Duration: time.Second}, 2 * time.Second, 10, time.Second, 20},
		{"staircase", Options{Start: 10, Step: 5, Max: 22, Interval: time.Second}, 3 * time.Second, 22, 5 * time.Second, 89},
		{"spike", Options{Baseline: 10, Peak: 100, Interval: time.Second, SpikeDuration: 100 * time.Millisecond}, 100 * time.Millisecond, 10, 2500 * time.Millisecond, 52},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := r.New(tt.name, tt.options)
			if err != nil {
				t.Fatal(err)
			}
			if got := p.RateAt(tt.at); got != tt.rate {
				t.Errorf("case %d: rate = %v, want %v", i, got, tt.rate)
			}
			got := p.(scheduler.Integrator).RecordsBetween(0, tt.to)
			if math.Abs(got-tt.records) > 1e-9 {
				t.Errorf("case %d: records = %v, want %v", i, got, tt.records)
			}
		})
	}
}

type steppedClock struct{ time.Time }

func (c *steppedClock) Now() time.Time { return c.Time }

func (c *steppedClock) WaitUntil(ctx context.Context, at time.Time) error {
	c.Time = at
	return ctx.Err()
}

func TestProfileSchedulerPreservesArea(t *testing.T) {
	r, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.New("spike", Options{Baseline: 100, Peak: 200, Interval: time.Second, SpikeDuration: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	for _, resolution := range []time.Duration{17 * time.Millisecond, 100 * time.Millisecond, 1200 * time.Millisecond} {
		var count int
		err := scheduler.Run(t.Context(), scheduler.Settings{
			Duration: 2 * time.Second, Resolution: resolution, MaxCatchup: 1000,
		}, p, &steppedClock{}, func(_ context.Context, batch scheduler.Batch) (int, error) {
			count += batch.Count
			return batch.Count, nil
		}, nil)
		if err != nil || count != 220 {
			t.Errorf("resolution %v: count=%d, error=%v", resolution, count, err)
		}
	}
}
