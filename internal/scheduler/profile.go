package scheduler

import "time"

// LoadProfile returns the target records per second at monotonic elapsed time.
// The scheduler assigns the record unit from the pipeline configuration.
type LoadProfile interface {
	RateAt(elapsed time.Duration) float64
}
