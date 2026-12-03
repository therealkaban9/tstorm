package report

import (
	"math/bits"
	"time"
)

// Latency records powers-of-two nanosecond buckets. Keep one per worker and
// merge them after completion. Quantiles are upper bounds of their buckets.
type Latency [64]uint64

func (h *Latency) Observe(elapsed time.Duration) {
	h[bits.Len64(uint64(max(0, elapsed)))]++
}

func (h *Latency) Merge(other Latency) {
	for index, count := range other {
		h[index] += count
	}
}

func (h Latency) QuantileUpperNS(percent uint64) uint64 {
	var total uint64
	for _, count := range h {
		total += count
	}
	if total == 0 || percent == 0 || percent > 100 {
		return 0
	}
	complement := 100 - percent
	rank := total - (total/100*complement + total%100*complement/100)
	var seen uint64
	for i, count := range h {
		seen += count
		if seen >= rank {
			return (uint64(1) << i) - 1
		}
	}
	return 0
}
