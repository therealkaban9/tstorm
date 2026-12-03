package profile

import (
	"fmt"
	"math"
	"time"

	"tstorm/internal/registry"
	"tstorm/internal/scheduler"
)

// Options contains the inputs used by the built-in basic profile factories.
type Options struct {
	Rate          float64
	Start         float64
	End           float64
	Step          float64
	Max           float64
	Baseline      float64
	Peak          float64
	Duration      time.Duration
	Interval      time.Duration
	SpikeDuration time.Duration
	Min           float64
	Amplitude     float64
	Phase         float64
	Period        time.Duration
	Warmup        time.Duration
	Steady        time.Duration
	Cooldown      time.Duration
	Seed          uint64
	Distribution  string
	Repeat        int
	Stages        []Stage
}

// Builtins returns the immutable registry of implemented rate profiles.
func Builtins() (registry.Registry[Options, scheduler.LoadProfile], error) {
	var builder registry.Builder[Options, scheduler.LoadProfile]
	for _, entry := range []struct {
		name string
		make registry.Factory[Options, scheduler.LoadProfile]
	}{
		{"constant", newConstant}, {"ramp", newRamp}, {"staircase", newStaircase}, {"spike", newSpike},
		{"sine", newSine}, {"random", newRandom}, {"soak", newSoak}, {"composite", newComposite},
	} {
		if err := builder.Register(entry.name, entry.make); err != nil {
			return builder.Build(), err
		}
	}
	return builder.Build(), nil
}

func validRate(rate float64) bool { return rate >= 0 && !math.IsInf(rate, 0) }

type constant float64

func newConstant(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Rate) {
		return nil, fmt.Errorf("rate must be finite and nonnegative")
	}
	return constant(o.Rate), nil
}

func (c constant) RateAt(time.Duration) float64 { return float64(c) }

func (c constant) RecordsBetween(from, to time.Duration) float64 {
	return float64(c) * (to - from).Seconds()
}

type ramp struct {
	start, end float64
	duration   time.Duration
}

func newRamp(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Start) || !validRate(o.End) || o.Duration <= 0 {
		return nil, fmt.Errorf("start and end must be finite nonnegative rates and duration must be positive")
	}
	return ramp{o.Start, o.End, o.Duration}, nil
}

func (r ramp) RateAt(t time.Duration) float64 {
	fraction := float64(min(max(t, 0), r.duration)) / float64(r.duration)
	return (1-fraction)*r.start + fraction*r.end
}

func (r ramp) RecordsBetween(from, to time.Duration) float64 {
	from = max(0, from)
	if to <= from {
		return 0
	}
	end := min(to, r.duration)
	var area float64
	if from < end {
		area = (r.RateAt(from)/2 + r.RateAt(end)/2) * (end - from).Seconds()
	}
	return area + r.end*(to-max(from, end)).Seconds()
}

type staircase struct {
	start, step, maximum float64
	interval             time.Duration
}

func newStaircase(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Start) || !validRate(o.Step) || !validRate(o.Max) || o.Step == 0 || o.Max < o.Start || o.Interval <= 0 {
		return nil, fmt.Errorf("invalid start, step, max or interval")
	}
	return staircase{o.Start, o.Step, o.Max, o.Interval}, nil
}

func (s staircase) RateAt(t time.Duration) float64 {
	steps := float64(max(0, t) / s.interval)
	return min(s.maximum, s.start+s.step*steps)
}

func (s staircase) RecordsBetween(from, to time.Duration) float64 {
	from = max(0, from)
	if to <= from {
		return 0
	}
	first, last := from/s.interval, to/s.interval
	if first == last {
		return s.RateAt(from) * (to - from).Seconds()
	}
	area := s.RateAt(from)*(s.interval-from%s.interval).Seconds() + s.RateAt(to)*(to%s.interval).Seconds()
	full := last - first - 1
	if full == 0 {
		return area
	}
	// The uncapped steps form an arithmetic series; the capped tail is constant.
	limit := math.Ceil((s.maximum - s.start) / s.step)
	uncapped := min(float64(full), max(0, limit-float64(first+1)))
	if uncapped > 0 {
		firstRate := s.RateAt((first + 1) * s.interval)
		lastRate := firstRate + (uncapped-1)*s.step
		area += (firstRate/2 + lastRate/2) * uncapped * s.interval.Seconds()
	}
	return area + s.maximum*(float64(full)-uncapped)*s.interval.Seconds()
}

type spike struct {
	baseline, peak     float64
	interval, duration time.Duration
}

func newSpike(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Baseline) || !validRate(o.Peak) || o.Peak < o.Baseline || o.SpikeDuration <= 0 || o.SpikeDuration > o.Interval {
		return nil, fmt.Errorf("invalid baseline, peak, interval or spike_duration")
	}
	return spike{o.Baseline, o.Peak, o.Interval, o.SpikeDuration}, nil
}

func (s spike) RateAt(t time.Duration) float64 {
	if max(0, t)%s.interval < s.duration {
		return s.peak
	}
	return s.baseline
}

func (s spike) RecordsBetween(from, to time.Duration) float64 {
	from = max(0, from)
	if to <= from {
		return 0
	}
	peakTime := func(t time.Duration) time.Duration {
		return (t/s.interval)*s.duration + min(t%s.interval, s.duration)
	}
	duringPeak := peakTime(to) - peakTime(from)
	return s.peak*duringPeak.Seconds() + s.baseline*(to-from-duringPeak).Seconds()
}
