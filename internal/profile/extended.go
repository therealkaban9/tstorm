package profile

import (
	"fmt"
	"math"
	"sort"
	"time"

	"tstorm/internal/scheduler"
)

type sine struct {
	baseline, amplitude, phase float64
	period                     time.Duration
}

func newSine(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Baseline) || !validRate(o.Amplitude) || o.Amplitude > o.Baseline ||
		math.IsNaN(o.Phase) || math.IsInf(o.Phase, 0) || o.Period <= 0 {
		return nil, fmt.Errorf("invalid sine baseline, amplitude, phase or period")
	}
	return sine{o.Baseline, o.Amplitude, math.Remainder(o.Phase, 2*math.Pi), o.Period}, nil
}

func (s sine) RateAt(t time.Duration) float64 {
	phase := 2*math.Pi*float64(max(0, t)%s.period)/float64(s.period) + s.phase
	return max(0, s.baseline+s.amplitude*math.Sin(phase))
}

func (s sine) RecordsBetween(from, to time.Duration) float64 {
	from = max(0, from)
	if to <= from {
		return 0
	}
	elapsed := to - from
	phase := 2 * math.Pi * float64(from%s.period) / float64(s.period)
	partial := math.Pi * float64(elapsed%s.period) / float64(s.period)
	// Integrate only the fractional cycle for the oscillation term.
	return max(0, s.baseline*elapsed.Seconds()+
		s.amplitude*(s.period.Seconds()/math.Pi)*math.Sin(partial)*math.Sin(phase+s.phase+partial))
}

type random struct {
	minimum, maximum float64
	interval         time.Duration
	seed             uint64
}

func newRandom(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Min) || !validRate(o.Max) || o.Max < o.Min || o.Interval <= 0 ||
		(o.Distribution != "" && o.Distribution != "uniform") {
		return nil, fmt.Errorf("invalid random range, update interval or distribution")
	}
	return random{o.Min, o.Max, o.Interval, o.Seed}, nil
}

func (r random) RateAt(t time.Duration) float64 {
	// SplitMix64 produces a stable sample from the seed and update interval.
	z := r.seed + (uint64(max(0, t)/r.interval)+1)*0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	unit := float64(z>>11) / (1 << 53)
	return r.minimum + (r.maximum-r.minimum)*unit
}

func (r random) RecordsBetween(from, to time.Duration) float64 {
	from = max(0, from)
	if to <= from {
		return 0
	}
	const exactSteps = 4096
	if to/r.interval-from/r.interval > exactSteps {
		// Cap work after a long pause. The error is at most half the
		// configured rate range multiplied by the interval length.
		return (r.minimum/2 + r.maximum/2) * (to - from).Seconds()
	}
	var records float64
	for from < to {
		span := min(r.interval-from%r.interval, to-from)
		records += r.RateAt(from) * span.Seconds()
		from += span
	}
	return records
}

// Stage gives a child profile its own local elapsed time within the sequence.
type Stage struct {
	Duration time.Duration
	Profile  scheduler.LoadProfile
}

type compositeStage struct {
	start, end time.Duration
	profile    scheduler.LoadProfile
	integral   scheduler.Integrator
	prefix     float64
}

type composite struct {
	stages          []compositeStage
	cycle, duration time.Duration
	recordsPerCycle float64
}

func newComposite(o Options) (scheduler.LoadProfile, error) {
	if len(o.Stages) == 0 || o.Repeat < 0 {
		return nil, fmt.Errorf("composite requires stages and a nonnegative repeat count")
	}
	c := composite{stages: make([]compositeStage, 0, len(o.Stages))}
	for _, stage := range o.Stages {
		integral, ok := stage.Profile.(scheduler.Integrator)
		if stage.Duration <= 0 || stage.Duration > time.Duration(math.MaxInt64)-c.cycle || !ok {
			return nil, fmt.Errorf("composite stages require positive duration and an integral profile")
		}
		end := c.cycle + stage.Duration
		c.stages = append(c.stages, compositeStage{c.cycle, end, stage.Profile, integral, c.recordsPerCycle})
		c.cycle = end
		c.recordsPerCycle += integral.RecordsBetween(0, stage.Duration)
		if !validRate(c.recordsPerCycle) {
			return nil, fmt.Errorf("composite record count exceeds supported bounds")
		}
	}
	repeat := max(o.Repeat, 1)
	if time.Duration(repeat) > time.Duration(math.MaxInt64)/c.cycle {
		return nil, fmt.Errorf("composite duration overflows time.Duration")
	}
	c.duration = c.cycle * time.Duration(repeat)
	return c, nil
}

func (c composite) stage(at time.Duration) compositeStage {
	i := sort.Search(len(c.stages), func(i int) bool { return at < c.stages[i].end })
	return c.stages[i]
}

func (c composite) RateAt(t time.Duration) float64 {
	if t >= c.duration {
		return 0
	}
	at := max(0, t) % c.cycle
	stage := c.stage(at)
	return stage.profile.RateAt(at - stage.start)
}

func (c composite) RecordsBetween(from, to time.Duration) float64 {
	from = min(max(0, from), c.duration)
	to = min(to, c.duration)
	if to <= from {
		return 0
	}
	startCycle, endCycle := from/c.cycle, to/c.cycle
	startOffset, endOffset := from%c.cycle, to%c.cycle
	if startCycle == endCycle {
		return c.withinCycle(startOffset, endOffset)
	}
	return c.withinCycle(startOffset, c.cycle) +
		float64(endCycle-startCycle-1)*c.recordsPerCycle +
		c.withinCycle(0, endOffset)
}

func (c composite) withinCycle(from, to time.Duration) float64 {
	if from >= to {
		return 0
	}
	start, end := c.stage(from), c.stage(to-1)
	if start.start == end.start {
		return start.integral.RecordsBetween(from-start.start, to-start.start)
	}
	complete := end.prefix - start.prefix - start.integral.RecordsBetween(0, start.end-start.start)
	return start.integral.RecordsBetween(from-start.start, start.end-start.start) +
		max(0, complete) + end.integral.RecordsBetween(0, to-end.start)
}

func newSoak(o Options) (scheduler.LoadProfile, error) {
	if !validRate(o.Start) || !validRate(o.Rate) || !validRate(o.End) || o.Warmup < 0 || o.Steady <= 0 || o.Cooldown < 0 {
		return nil, fmt.Errorf("invalid soak rates or stage durations")
	}
	var stages []Stage
	if o.Warmup > 0 {
		stages = append(stages, Stage{o.Warmup, ramp{o.Start, o.Rate, o.Warmup}})
	}
	stages = append(stages, Stage{o.Steady, constant(o.Rate)})
	if o.Cooldown > 0 {
		stages = append(stages, Stage{o.Cooldown, ramp{o.Rate, o.End, o.Cooldown}})
	}
	return newComposite(Options{Stages: stages, Repeat: 1})
}
