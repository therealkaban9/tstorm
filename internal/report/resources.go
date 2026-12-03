package report

import "runtime/metrics"

// Resources tracks coarse-grained process observations outside the worker hot path.
type Resources struct {
	PeakHeapBytes  uint64 `json:"peak_heap_bytes"`
	PeakGoroutines uint64 `json:"peak_goroutines"`
	GCCycles       uint64 `json:"gc_cycles"`
	PeakRSSBytes   uint64 `json:"peak_rss_bytes,omitempty"`
	initialCycles  uint64
	started        bool
	samples        [3]metrics.Sample
}

func (r *Resources) Observe() {
	if !r.started {
		r.samples[0].Name = "/memory/classes/heap/objects:bytes"
		r.samples[1].Name = "/sched/goroutines:goroutines"
		r.samples[2].Name = "/gc/cycles/total:gc-cycles"
	}
	metrics.Read(r.samples[:])
	r.PeakHeapBytes = max(r.PeakHeapBytes, readUint(r.samples[0].Value))
	r.PeakGoroutines = max(r.PeakGoroutines, readUint(r.samples[1].Value))
	cycles := readUint(r.samples[2].Value)
	if !r.started {
		r.started = true
		r.initialCycles = cycles
	}
	if cycles >= r.initialCycles {
		r.GCCycles = cycles - r.initialCycles
	}
	r.PeakRSSBytes = max(r.PeakRSSBytes, peakRSS())
}

func readUint(value metrics.Value) uint64 {
	if value.Kind() != metrics.KindUint64 {
		return 0
	}
	return value.Uint64()
}
