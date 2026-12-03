package localrun

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/logs"
)

const jobReservationBytes = 64

var messages = [...]string{
	"request completed", "task acknowledged", "scheduled job finished", "service heartbeat",
}

// Result separates scheduled load, misses, completed exports and unfinished work.
type Result struct {
	Scheduled uint64 `json:"scheduled"`
	Generated uint64 `json:"generated"`
	Accepted  uint64 `json:"accepted"`
	Unknown   uint64 `json:"unknown"`
	Missed    uint64 `json:"missed"`
	Evicted   uint64 `json:"evicted"`
	Remaining uint64 `json:"remaining"`
	Bytes     uint64 `json:"bytes"`
}

type localPlan struct {
	scheduler     scheduler.Settings
	profile       scheduler.LoadProfile
	queueRecords  int
	pipeline      config.Pipeline
	exporter      config.Exporter
	workers       int
	maxBatchBytes int
}

func makePlan(cfg config.Scenario) (localPlan, error) {
	if err := config.Validate(cfg); err != nil {
		return localPlan{}, err
	}
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "logs" || cfg.Scheduler.Mode != "open_loop" {
		return localPlan{}, fmt.Errorf("local logs run requires one logs pipeline and open_loop mode")
	}
	p := cfg.Pipelines[0]
	if len(p.Exporters) != 1 || p.Fanout != (config.Fanout{}) {
		return localPlan{}, fmt.Errorf("local logs run requires one exporter")
	}
	dest := cfg.Exporters[p.Exporters[0]]
	if !slices.Contains([]string{"discard", "stdout", "file"}, dest.Type) ||
		(dest.Encoding != "" && dest.Encoding != "ndjson") || dest.Compression != "" {
		return localPlan{}, fmt.Errorf("local logs run supports uncompressed NDJSON with discard, stdout or file")
	}
	g := cfg.Generators[p.Generator]
	if len(g.Styles) > 1 || (len(g.Styles) == 1 && (g.Styles[0].Name != "json" || g.Styles[0].Weight <= 0)) ||
		len(g.Severity) > 0 || g.MessageSize != (config.MessageSize{}) || g.Stacktrace != (config.Stacktrace{}) ||
		g.Attributes != (config.Attributes{}) || g.Multiline != (config.Multiline{}) {
		return localPlan{}, fmt.Errorf("local logs run supports the default JSON style and message options")
	}
	if cfg.Observability.Metrics.Enabled || cfg.Observability.Health.Enabled || cfg.Observability.Pprof.Enabled {
		return localPlan{}, fmt.Errorf("local logs run does not yet expose observability servers")
	}
	if cfg.Runtime.GOMAXPROCS != 0 || cfg.Transport.Retry.Enabled {
		return localPlan{}, fmt.Errorf("local logs run does not support process CPU overrides or retries")
	}
	if cfg.Report.Enabled {
		return localPlan{}, fmt.Errorf("local logs run currently returns a final report to stderr")
	}
	profiles, err := config.BuildProfiles(cfg)
	if err != nil {
		return localPlan{}, err
	}
	queueBytes, err := config.ByteSize(p.Queue.MaxBytes)
	if err != nil {
		return localPlan{}, err
	}
	queueRecords := int(min(int64(p.Queue.Capacity), queueBytes/jobReservationBytes))
	if queueRecords < 1 {
		return localPlan{}, fmt.Errorf("queue byte limit is too small for a scheduling entry")
	}
	batchBytes, err := config.ByteSize(p.Batch.MaxBytes)
	if err != nil {
		return localPlan{}, err
	}
	memoryBudget, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil {
		return localPlan{}, err
	}
	workers := cfg.Runtime.Workers
	if p.Workers != nil {
		workers = *p.Workers
	}
	// The mutable batch can hold at most one overflow record before a flush.
	if batchBytes > math.MaxInt || batchBytes > (memoryBudget-int64(queueRecords)*jobReservationBytes)/2/int64(workers) {
		return localPlan{}, fmt.Errorf("worker buffers exceed the configured memory budget")
	}
	return localPlan{
		scheduler: scheduler.Settings{
			Duration: cfg.Runtime.Duration, Resolution: min(cfg.Scheduler.Resolution, p.Batch.FlushInterval),
			MaxCatchup: min(cfg.Scheduler.MaxCatchupBurst, queueRecords),
		},
		profile: profiles[p.Profile], queueRecords: queueRecords, pipeline: p, exporter: dest,
		workers: workers, maxBatchBytes: int(batchBytes),
	}, nil
}

// CheckLogs checks local mode without allocating worker buffers or opening sinks.
func CheckLogs(cfg config.Scenario) error {
	_, err := makePlan(cfg)
	return err
}

// RunLogs executes the currently supported local JSON log pipeline.
func RunLogs(ctx context.Context, cfg config.Scenario, stdout io.Writer) (Result, error) {
	plan, err := makePlan(cfg)
	var result Result
	if err != nil {
		return result, err
	}
	queue, err := engine.NewQueue[scheduler.Batch](plan.queueRecords, int64(plan.queueRecords)*jobReservationBytes, engine.QueuePolicy(plan.pipeline.Queue.Policy))
	if err != nil {
		return result, err
	}
	sink, err := localSink(plan.exporter, stdout)
	if err != nil {
		return result, err
	}
	writeGate := make(chan struct{}, 1)
	send := func(ctx context.Context, data []byte, count int) (engine.ExportResult, error) {
		if plan.exporter.Type != "discard" {
			select {
			case writeGate <- struct{}{}:
				defer func() { <-writeGate }()
			case <-ctx.Done():
				return engine.ExportResult{}, ctx.Err()
			}
		}
		return sink.Send(ctx, data, count)
	}
	workers := make([]logWorker, plan.workers)
	handlers := make([]engine.Handler[scheduler.Batch], plan.workers)
	for i := range workers {
		workers[i] = logWorker{
			service: cfg.Metadata.Name, seed: uint64(cfg.Runtime.Seed), maxItems: plan.pipeline.Batch.MaxItems,
			maxBytes: plan.maxBatchBytes, interval: plan.pipeline.Batch.FlushInterval, send: send,
		}
		handlers[i] = workers[i].process
	}
	_, err = engine.RunLifecycle(ctx, queue, handlers, cfg.Runtime.ShutdownTimeout, engine.LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			return scheduler.Run(ctx, plan.scheduler, plan.profile, nil,
				func(ctx context.Context, job scheduler.Batch) (int, error) {
					admission, err := queue.Push(ctx, job, int64(job.Count)*jobReservationBytes)
					if admission.Accepted {
						result.Evicted += uint64(admission.DroppedBytes) / jobReservationBytes
						return job.Count, err
					}
					// The scheduler accounts for dropped incoming work as missed.
					return 0, err
				}, func(tick scheduler.Tick) {
					result.Scheduled += tick.Planned
					result.Missed += tick.Missed
				})
		},
		Close: sink.Close,
	})
	for i := range workers {
		worker := &workers[i]
		result.Generated += worker.generated
		result.Accepted += worker.accepted
		result.Unknown += worker.unknown
		result.Bytes += worker.bytes
	}
	result.Remaining = result.Scheduled - result.Missed - result.Evicted - result.Accepted - result.Unknown
	return result, err
}

func localSink(spec config.Exporter, stdout io.Writer) (engine.EncodedSink, error) {
	switch spec.Type {
	case "discard":
		return exporter.Discard{}, nil
	case "stdout":
		return exporter.NewWriter(stdout), nil
	case "file":
		return exporter.NewFile(spec.Path)
	default:
		return nil, fmt.Errorf("unsupported local log exporter")
	}
}

type logWorker struct {
	service                             string
	seed                                uint64
	maxItems, maxBytes                  int
	interval                            time.Duration
	send                                func(context.Context, []byte, int) (engine.ExportResult, error)
	buffer                              []byte
	generated, accepted, unknown, bytes uint64
}

func (w *logWorker) process(ctx context.Context, job scheduler.Batch) error {
	count := 0
	var deadline time.Time
	w.buffer = w.buffer[:0]
	for i := 0; i < job.Count; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		sequence := job.Sequence + uint64(i)
		record := logs.Record{
			Timestamp: job.Timestamp, Level: "INFO", Service: w.service,
			Message:  messages[(sequence^w.seed)%uint64(len(messages))],
			Sequence: sequence, HasSequence: true,
		}
		previous := len(w.buffer)
		data, err := logs.AppendNDJSON(w.buffer, record, w.maxBytes-1)
		if err != nil {
			return err
		}
		w.generated++
		now := time.Now()
		if count > 0 && (len(data) > w.maxBytes || !now.Before(deadline)) {
			if err := w.flush(ctx, data[:previous], count); err != nil {
				return err
			}
			n := copy(data, data[previous:])
			data = data[:n]
			count = 0
		}
		if count == 0 {
			deadline = now.Add(w.interval)
		}
		w.buffer = data
		count++
		if count == w.maxItems || len(data) == w.maxBytes {
			if err := w.flush(ctx, data, count); err != nil {
				return err
			}
			w.buffer = w.buffer[:0]
			count = 0
		}
	}
	return w.flush(ctx, w.buffer, count)
}

func (w *logWorker) flush(ctx context.Context, payload []byte, count int) error {
	if count == 0 {
		return nil
	}
	result, err := w.send(ctx, payload, count)
	w.accepted += uint64(result.Accepted)
	w.unknown += uint64(result.Unknown)
	w.bytes += uint64(result.Bytes)
	return err
}
