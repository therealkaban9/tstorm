package observability

import (
	"context"
	"fmt"
	"io"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

type pipelineKey struct{}

type Pipeline struct {
	transport                                               Transport
	planned, enqueued, missed, evicted                      atomic.Uint64
	generated, attempts, accepted, rejected, unknown, bytes atomic.Uint64
	queueCount, queueBytes, lag, workers                    atomic.Int64
	workNS                                                  atomic.Uint64
	workBatches                                             atomic.Uint64
	scheduleLatency, workLatency                            latencyHistogram
}

func (p *Pipeline) Schedule(planned, enqueued, missed, evicted uint64, depth int, bytes int64, lag time.Duration) {
	if p == nil {
		return
	}
	p.planned.Add(planned)
	p.enqueued.Add(enqueued)
	p.missed.Add(missed)
	p.evicted.Add(evicted)
	p.queueCount.Store(int64(depth))
	p.queueBytes.Store(bytes)
	p.lag.Store(int64(lag))
	p.scheduleLatency.observe(lag)
}

func (p *Pipeline) Work(generated, attempts, accepted, rejected, unknown, bytes uint64, elapsed time.Duration) {
	if p == nil {
		return
	}
	p.generated.Add(generated)
	p.attempts.Add(attempts)
	p.accepted.Add(accepted)
	p.rejected.Add(rejected)
	p.unknown.Add(unknown)
	p.bytes.Add(bytes)
	p.workNS.Add(uint64(elapsed))
	p.workBatches.Add(1)
	p.workLatency.observe(elapsed)
}

func (p *Pipeline) Workers(count int) {
	if p != nil {
		p.workers.Store(int64(count))
	}
}

type namedPipeline struct {
	name, signal       string
	exporter, protocol string
	data               *Pipeline
}

type Registry struct {
	pipelines []namedPipeline
	index     map[string]*Pipeline
}

type PipelineName struct{ Name, Signal, Exporter, Protocol string }

func NewRegistry(names []PipelineName) *Registry {
	r := &Registry{index: make(map[string]*Pipeline, len(names))}
	for _, name := range names {
		p := &Pipeline{}
		r.pipelines = append(r.pipelines, namedPipeline{name.Name, name.Signal, name.Exporter, name.Protocol, p})
		r.index[name.Name] = p
	}
	return r
}

func (r *Registry) Attach(ctx context.Context) context.Context {
	return context.WithValue(ctx, pipelineKey{}, r)
}

func FromContext(ctx context.Context, name string) *Pipeline {
	if r, ok := ctx.Value(pipelineKey{}).(*Registry); ok {
		return r.index[name]
	}
	return nil
}

func metricLabel(value string) string {
	return strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n").Replace(value)
}

func pipelineLabels(entry namedPipeline) string {
	return `pipeline="` + metricLabel(entry.name) + `",signal="` + metricLabel(entry.signal) + `"`
}

func (r *Registry) Write(w io.Writer) error {
	var text strings.Builder
	for _, entry := range r.pipelines {
		p := entry.data
		labels := pipelineLabels(entry)
		label := "{" + labels + "} "
		emit := func(name, value string) {
			text.WriteString(name)
			text.WriteString(label)
			text.WriteString(value)
			text.WriteByte('\n')
		}
		for _, c := range []struct {
			name  string
			value uint64
		}{
			{"tstorm_scheduled_total", p.planned.Load()}, {"tstorm_enqueued_total", p.enqueued.Load()},
			{"tstorm_missed_total", p.missed.Load()}, {"tstorm_evicted_total", p.evicted.Load()},
			{"tstorm_dropped_total", p.missed.Load() + p.evicted.Load()},
			{"tstorm_generated_total", p.generated.Load()}, {"tstorm_export_attempts_total", p.attempts.Load()},
			{"tstorm_accepted_total", p.accepted.Load()}, {"tstorm_rejected_total", p.rejected.Load()},
			{"tstorm_unknown_total", p.unknown.Load()}, {"tstorm_export_bytes_total", p.bytes.Load()},
			{"tstorm_work_batches_total", p.workBatches.Load()},
		} {
			emit(c.name, strconv.FormatUint(c.value, 10))
		}
		emit("tstorm_work_seconds_total", seconds(float64(p.workNS.Load())))
		emit("tstorm_scheduler_lag_seconds", seconds(float64(p.lag.Load())))
		emit("tstorm_queue_batches", strconv.FormatInt(p.queueCount.Load(), 10))
		emit("tstorm_queue_bytes", strconv.FormatInt(p.queueBytes.Load(), 10))
		emit("tstorm_workers", strconv.FormatInt(p.workers.Load(), 10))
	}
	text.WriteString("# TYPE tstorm_scheduler_lag_duration_seconds histogram\n")
	for _, entry := range r.pipelines {
		entry.data.scheduleLatency.write(&text, "tstorm_scheduler_lag_duration_seconds", pipelineLabels(entry))
	}
	text.WriteString("# TYPE tstorm_work_duration_seconds histogram\n")
	for _, entry := range r.pipelines {
		entry.data.workLatency.write(&text, "tstorm_work_duration_seconds", pipelineLabels(entry))
	}

	for _, metric := range []struct {
		name            string
		selectHistogram func(*Transport) *latencyHistogram
	}{
		{"tstorm_otlp_slot_wait_seconds", func(t *Transport) *latencyHistogram { return &t.slot }},
		{"tstorm_otlp_response_seconds", func(t *Transport) *latencyHistogram { return &t.response }},
	} {
		fmt.Fprintf(&text, "# TYPE %s histogram\n", metric.name)
		for _, entry := range r.pipelines {
			if entry.protocol != "" {
				metric.selectHistogram(&entry.data.transport).write(&text, metric.name, transportLabels(entry))
			}
		}
	}
	for _, entry := range r.pipelines {
		if entry.protocol != "" {
			entry.data.transport.write(&text, transportLabels(entry))
		}
	}

	samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/sched/goroutines:goroutines"}, {Name: "/gc/cycles/total:gc-cycles"}}
	metrics.Read(samples)
	_, _ = fmt.Fprintf(&text, "tstorm_runtime_heap_bytes %d\ntstorm_runtime_goroutines %d\ntstorm_runtime_gc_cycles_total %d\n",
		samples[0].Value.Uint64(), samples[1].Value.Uint64(), samples[2].Value.Uint64())

	_, err := io.WriteString(w, text.String())
	return err
}

func transportLabels(entry namedPipeline) string {
	return pipelineLabels(entry) + `,exporter="` + metricLabel(entry.exporter) + `",protocol="` + entry.protocol + `"`
}

// Delivery returns cumulative counters for progress logging.
func (p *Pipeline) Delivery() (generated, attempts, accepted, rejected, unknown uint64) {
	return p.generated.Load(), p.attempts.Load(), p.accepted.Load(), p.rejected.Load(), p.unknown.Load()
}

// Traffic returns cumulative load counters aggregated by signal.
func (r *Registry) Traffic() map[string]Traffic {
	out := make(map[string]Traffic, 3)
	for _, entry := range r.pipelines {
		p := entry.data
		sample := out[entry.signal]
		sample.Scheduled += p.planned.Load()
		sample.Generated += p.generated.Load()
		sample.Dropped += p.missed.Load() + p.evicted.Load()
		out[entry.signal] = sample
	}
	return out
}

// Traffic contains scheduled, generated, and dropped items in the signal's rate unit.
type Traffic struct{ Scheduled, Generated, Dropped uint64 }
