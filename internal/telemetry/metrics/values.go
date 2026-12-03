package metrics

import (
	"fmt"
	"math"
	"slices"
	"sort"
)

// Counter generates reproducible values from a per-series observation ordinal.
// A reset interval of zero preserves monotonicity indefinitely.
type Counter struct {
	step       float64
	resetEvery uint64
}

func NewCounter(step float64, resetEvery uint64) (Counter, error) {
	if !finite(step) || step <= 0 || step > math.MaxFloat64/float64(math.MaxUint64) {
		return Counter{}, fmt.Errorf("counter increment is out of range")
	}
	return Counter{step, resetEvery}, nil
}

func (c Counter) Value(ordinal uint64) float64 {
	if c.resetEvery > 0 {
		ordinal %= c.resetEvery
	}
	return c.step * float64(ordinal)
}

// Gauge generates deterministic, independently sampled values inside a range.
type Gauge struct {
	minimum, maximum float64
	seed             uint64
}

func NewGauge(minimum, maximum float64, seed uint64) (Gauge, error) {
	if !finite(minimum) || !finite(maximum) || minimum > maximum {
		return Gauge{}, fmt.Errorf("invalid gauge range")
	}
	return Gauge{minimum, maximum, seed}, nil
}

func (g Gauge) Value(ordinal uint64) float64 {
	n := g.seed + (ordinal+1)*0x9e3779b97f4a7c15
	n = (n ^ (n >> 30)) * 0xbf58476d1ce4e5b9
	n = (n ^ (n >> 27)) * 0x94d049bb133111eb
	unit := float64((n^(n>>31))>>11) / (1 << 53)
	return (1-unit)*g.minimum + unit*g.maximum
}

type Bucket struct {
	UpperBound float64
	Cumulative uint64
}

type Quantile struct {
	Phi   float64
	Value float64
}

// Observations generates cumulative histogram and summary snapshots from a
// repeating distribution fixture. It has no mutable state and lets workers
// build snapshots for any ordinal without replaying prior observations.
type Observations struct {
	values []float64
	prefix []float64
}

func NewObservations(values []float64) (Observations, error) {
	if len(values) == 0 {
		return Observations{}, fmt.Errorf("at least one observation value is required")
	}
	for i, value := range values {
		if !finite(value) || value < 0 || (i > 0 && value < values[i-1]) {
			return Observations{}, fmt.Errorf("observation values must be finite, nonnegative and sorted")
		}
	}
	prefix := make([]float64, len(values)+1)
	for i, value := range values {
		prefix[i+1] = prefix[i] + value
	}
	if !finite(prefix[len(values)]) || values[len(values)-1] > math.MaxFloat64/float64(math.MaxUint64) {
		return Observations{}, fmt.Errorf("observation values exceed supported cumulative sum")
	}
	return Observations{values: slices.Clone(values), prefix: prefix}, nil
}

func (o Observations) Sum(count uint64) float64 {
	slots := uint64(len(o.values))
	return float64(count/slots)*o.prefix[len(o.values)] + o.prefix[count%slots]
}

func (o Observations) cumulative(count uint64, slots int) uint64 {
	n := uint64(len(o.values))
	return (count/n)*uint64(slots) + min(count%n, uint64(slots))
}

type Histogram struct {
	observations Observations
	bounds       []float64
	slots        []int
}

func NewHistogram(o Observations, bounds []float64) (Histogram, error) {
	if len(o.values) == 0 || len(bounds) == 0 {
		return Histogram{}, fmt.Errorf("histogram requires observations and bucket bounds")
	}
	slots := make([]int, len(bounds))
	for i, bound := range bounds {
		if !finite(bound) || (i > 0 && bound <= bounds[i-1]) {
			return Histogram{}, fmt.Errorf("histogram bounds must be finite and increasing")
		}
		slots[i] = sort.Search(len(o.values), func(i int) bool { return o.values[i] > bound })
	}
	return Histogram{o, slices.Clone(bounds), slots}, nil
}

// Snapshot appends finite cumulative buckets and the implicit +Inf bucket.
func (h Histogram) Snapshot(dst []Bucket, count uint64) (buckets []Bucket, sum float64) {
	for i, bound := range h.bounds {
		dst = append(dst, Bucket{bound, h.observations.cumulative(count, h.slots[i])})
	}
	return append(dst, Bucket{math.Inf(1), count}), h.observations.Sum(count)
}

type Summary struct {
	observations Observations
	quantiles    []float64
}

func NewSummary(o Observations, quantiles []float64) (Summary, error) {
	if len(o.values) == 0 {
		return Summary{}, fmt.Errorf("summary requires observations")
	}
	for i, q := range quantiles {
		if !finite(q) || q < 0 || q > 1 || (i > 0 && q <= quantiles[i-1]) {
			return Summary{}, fmt.Errorf("summary quantiles must be increasing in [0,1]")
		}
	}
	return Summary{o, slices.Clone(quantiles)}, nil
}

// Snapshot appends nearest-rank quantiles over all observations so far. Empty
// populations have NaN quantiles and zero cumulative sum.
func (s Summary) Snapshot(dst []Quantile, count uint64) (quantiles []Quantile, sum float64) {
	for _, phi := range s.quantiles {
		value := math.NaN()
		if count > 0 {
			target := math.Ceil(phi * float64(count))
			rank := count
			if target < float64(count) {
				rank = max(1, uint64(target))
			}
			index := sort.Search(len(s.observations.values), func(i int) bool {
				return s.observations.cumulative(count, i+1) >= rank
			})
			value = s.observations.values[index]
		}
		dst = append(dst, Quantile{phi, value})
	}
	return dst, s.observations.Sum(count)
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
