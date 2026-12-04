package observability

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type transportKey struct{}

// Transport records a bounded set of status codes for one configured exporter.
type Transport struct {
	slot, response                                             latencyHistogram
	inFlight                                                   atomic.Int64
	retries, timeouts, canceled, partial, errors, slotFailures atomic.Uint64
	statuses                                                   [600]atomic.Uint64
}

func (p *Pipeline) WithTransport(ctx context.Context) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, transportKey{}, &p.transport)
}

func TransportFrom(ctx context.Context) *Transport {
	t, _ := ctx.Value(transportKey{}).(*Transport)
	return t
}

func (t *Transport) Slot(elapsed time.Duration, acquired bool) {
	t.slot.observe(elapsed)
	if !acquired {
		t.slotFailures.Add(1)
	}
}

func (t *Transport) Begin() { t.inFlight.Add(1) }

func (t *Transport) End(elapsed time.Duration, status int) {
	t.inFlight.Add(-1)
	t.response.observe(elapsed)
	if status >= 0 && status < len(t.statuses) {
		t.statuses[status].Add(1)
	}
}

func (t *Transport) Attempt(retry, timeout, canceled, partial, failed bool) {
	if retry {
		t.retries.Add(1)
	}
	if timeout {
		t.timeouts.Add(1)
	}
	if canceled {
		t.canceled.Add(1)
	}
	if partial {
		t.partial.Add(1)
	}
	if failed {
		t.errors.Add(1)
	}
}

func (t *Transport) write(out *strings.Builder, labels string) {
	for i := range t.statuses {
		if count := t.statuses[i].Load(); count != 0 {
			fmt.Fprintf(out, "tstorm_otlp_responses_total{%s,code=%q} %d\n", labels, strconv.Itoa(i), count)
		}
	}
	fmt.Fprintf(out, "tstorm_otlp_in_flight{%s} %d\n", labels, t.inFlight.Load())
	for _, counter := range []struct {
		name  string
		value uint64
	}{
		{"retries", t.retries.Load()}, {"timeouts", t.timeouts.Load()}, {"canceled", t.canceled.Load()},
		{"partial", t.partial.Load()}, {"errors", t.errors.Load()}, {"slot_failures", t.slotFailures.Load()},
	} {
		fmt.Fprintf(out, "tstorm_otlp_%s_total{%s} %d\n", counter.name, labels, counter.value)
	}
}
