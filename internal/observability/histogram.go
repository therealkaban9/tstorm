package observability

import (
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var latencyBounds = [...]time.Duration{
	10 * time.Microsecond, 100 * time.Microsecond, time.Millisecond,
	2 * time.Millisecond, 5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond,
	50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2 * time.Second, 3 * time.Second, 5 * time.Second, 10 * time.Second,
}

type latencyHistogram struct {
	counts [len(latencyBounds) + 1]atomic.Uint64
	sum    atomic.Uint64
}

func (h *latencyHistogram) observe(elapsed time.Duration) {
	elapsed = max(0, elapsed)
	i := 0
	for i < len(latencyBounds) && elapsed > latencyBounds[i] {
		i++
	}
	h.counts[i].Add(1)
	h.sum.Add(uint64(elapsed))
}

func (h *latencyHistogram) write(dst *strings.Builder, name, labels string) {
	var count uint64
	for i, bound := range latencyBounds {
		count += h.counts[i].Load()
		fmt.Fprintf(dst, "%s_bucket{%s,le=%q} %d\n", name, labels, seconds(float64(bound)), count)
	}
	count += h.counts[len(latencyBounds)].Load()
	fmt.Fprintf(dst, "%s_bucket{%s,le=\"+Inf\"} %d\n", name, labels, count)
	fmt.Fprintf(dst, "%s_count{%s} %d\n", name, labels, count)
	fmt.Fprintf(dst, "%s_sum{%s} %s\n", name, labels, seconds(float64(h.sum.Load())))
}

func seconds(nanoseconds float64) string {
	return strconv.FormatFloat(nanoseconds/float64(time.Second), 'g', -1, 64)
}
