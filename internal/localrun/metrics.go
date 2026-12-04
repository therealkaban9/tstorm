package localrun

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/observability"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/metrics"
)

type pushPlan struct {
	pipeline  config.Pipeline
	target    config.Exporter
	catalog   scrapePlan
	profile   scheduler.LoadProfile
	maxBytes  int
	queueSize int
}

func makePushPlan(cfg config.Scenario) (pushPlan, error) {
	if err := config.Validate(cfg); err != nil {
		return pushPlan{}, err
	}
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "metrics" || cfg.Scheduler.Mode != "open_loop" {
		return pushPlan{}, fmt.Errorf("run metrics requires one open_loop metrics pipeline")
	}
	p := cfg.Pipelines[0]
	workers := cfg.Runtime.Workers
	if p.Workers != nil {
		workers = *p.Workers
	}
	if workers != 1 || len(p.Exporters) != 1 || p.Fanout != (config.Fanout{}) {
		return pushPlan{}, fmt.Errorf("scalar metrics push requires one worker and one exporter")
	}
	e := cfg.Exporters[p.Exporters[0]]
	if e.Type != "discard" && e.Type != "prometheus_remote_write" && e.Type != "otlp_http" && e.Type != "otlp_grpc" {
		return pushPlan{}, fmt.Errorf("run metrics supports discard, prometheus_remote_write and OTLP")
	}
	if e.Type == "prometheus_remote_write" && ((e.Version != "" && e.Version != "1.0") ||
		(e.Compression != "" && e.Compression != "snappy") || (e.Encoding != "" && e.Encoding != "protobuf")) {
		return pushPlan{}, fmt.Errorf("remote write requires version 1.0 with protobuf and Snappy")
	}
	if e.Type == "prometheus_remote_write" && e.TLS != nil && (e.TLS.CAFile != "" || e.TLS.InsecureSkipVerify) {
		return pushPlan{}, fmt.Errorf("scalar metrics push uses the system TLS trust store")
	}
	if isOTLPLogExporter(e.Type) && ((e.Encoding != "" && e.Encoding != "protobuf") ||
		(e.Compression != "" && (e.Type != "otlp_grpc" || e.Compression != "gzip"))) {
		return pushPlan{}, fmt.Errorf("unsupported OTLP metric encoding or compression")
	}

	if cfg.Report.Enabled {
		return pushPlan{}, fmt.Errorf("scalar metrics push supports the final stderr summary")
	}
	size, err := config.ByteSize(p.Batch.MaxBytes)
	if err != nil || size < 128 || size > math.MaxInt32 {
		return pushPlan{}, fmt.Errorf("invalid scalar metrics batch byte limit")
	}
	queueBytes, err := config.ByteSize(p.Queue.MaxBytes)
	if err != nil || queueBytes < jobReservationBytes {
		return pushPlan{}, fmt.Errorf("queue byte limit is too small")
	}
	budget, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil || size > budget/4 {
		return pushPlan{}, fmt.Errorf("scalar metrics batch exceeds the memory budget")
	}
	queueSize := int(min(int64(p.Queue.Capacity), min(queueBytes, budget/4)/jobReservationBytes))
	if queueSize == 0 {
		return pushPlan{}, fmt.Errorf("queue exceeds the memory budget")
	}
	catalog, err := makeScalarCatalog(cfg, p)
	if err != nil {
		return pushPlan{}, err
	}
	profiles, err := config.BuildProfiles(cfg)
	if err != nil {
		return pushPlan{}, err
	}
	return pushPlan{p, e, catalog, profiles[p.Profile], int(size), queueSize}, nil
}

// CheckMetrics validates scalar push without opening connections.
func CheckMetrics(cfg config.Scenario) error {
	_, err := makePushPlan(cfg)
	return err
}

type metricSlot struct {
	model  metrics.Series
	series metrics.RemoteSeries
	kind   metrics.Kind
	last   int64
	seen   bool
}

type MetricsResult struct {
	Scheduled      uint64 `json:"scheduled_samples"`
	Generated      uint64 `json:"generated_samples"`
	Accepted       uint64 `json:"accepted_samples"`
	Rejected       uint64 `json:"rejected_samples"`
	Unknown        uint64 `json:"unknown_samples"`
	Missed         uint64 `json:"missed_samples"`
	Evicted        uint64 `json:"evicted_samples"`
	TimestampDrops uint64 `json:"timestamp_drops"`
	Remaining      uint64 `json:"remaining_samples"`
	Bytes          uint64 `json:"bytes"`
	Attempts       int    `json:"export_attempts"`
}

// RunMetrics runs one ordered scalar metrics pipeline.
func RunMetrics(ctx context.Context, cfg config.Scenario) (MetricsResult, error) {
	return runMetrics(ctx, cfg, nil)
}

func runMetrics(ctx context.Context, cfg config.Scenario, budget *engine.QueueBudget) (MetricsResult, error) {
	var result MetricsResult
	plan, err := makePushPlan(cfg)
	if err != nil {
		return result, err
	}
	queue, err := engine.NewQueueWithBudget[scheduler.Batch](plan.queueSize, int64(plan.queueSize)*jobReservationBytes, engine.QueuePolicy(plan.pipeline.Queue.Policy), budget)
	if err != nil {
		return result, err
	}
	encoder, err := metrics.NewRemoteWriteEncoder(plan.maxBytes)
	if err != nil {
		return result, err
	}
	slots := make([]metricSlot, 0, plan.catalog.series)
	for _, f := range plan.catalog.families {
		for _, point := range f.Points {
			series, err := metrics.NewRemoteSeries(point.Series, nil)
			if err != nil {
				return result, err
			}
			slots = append(slots, metricSlot{model: point.Series, series: series, kind: f.Family.Kind})
		}
	}
	var sink engine.EncodedSink = exporter.Discard{}
	if plan.target.Type == "prometheus_remote_write" {
		headers := make(http.Header)
		if plan.target.Auth != nil {
			headers.Set("Authorization", "Bearer "+plan.target.Auth.Token())
		}
		sink, err = exporter.NewRemoteWriteHTTP(exporter.HTTPOptions{
			Endpoint: plan.target.Endpoint, Timeout: cfg.Transport.Timeout, DialTimeout: cfg.Transport.Timeout,
			IdleTimeout: max(time.Second, cfg.Transport.Keepalive), MaxInFlight: cfg.Transport.MaxInFlight,
			MaxResponseBytes: 64 << 10, Header: headers,
		})
		if err != nil {
			return result, err
		}
	}
	var otlp otlpSink
	closeSink := sink.Close
	if isOTLPLogExporter(plan.target.Type) {
		otlp, err = openOTLPSink(plan.target, cfg.Transport, plan.maxBytes)
		if err != nil {
			return result, err
		}
		closeSink = otlp.Close
	}
	started := time.Now().UnixMilli()

	monitor := observability.FromContext(ctx, plan.pipeline.Name)
	monitor.Workers(1)
	defer monitor.Workers(0)
	var lastEvicted uint64
	var worker MetricsResult
	var payload []byte
	chunk := min(plan.pipeline.Batch.MaxItems, plan.maxBytes/128)
	touched := make([]int, 0, min(chunk, len(slots)))
	batch := make([]metrics.RemoteSeries, 0, cap(touched))
	policy := exporter.RetryPolicy{MaxAttempts: 1}
	if r := cfg.Transport.Retry; r.Enabled {
		policy = exporter.RetryPolicy{MaxAttempts: r.MaxAttempts, InitialBackoff: r.InitialBackoff, MaxBackoff: r.MaxBackoff, Jitter: r.Jitter, RetryUnknown: r.RetryUnknown}
	}
	handler := func(ctx context.Context, job scheduler.Batch) error {
		for first := 0; first < job.Count; first += chunk {
			if err := ctx.Err(); err != nil {
				return err
			}
			count := 0
			for i := first; i < first+min(chunk, job.Count-first); i++ {
				seq := job.Sequence + uint64(i)
				index := int(seq % uint64(len(slots)))
				slot := &slots[index]
				stamp := job.Timestamp.Add(time.Duration(float64(job.Interval) * float64(i) / float64(job.Count))).UnixMilli()
				if slot.seen && stamp <= slot.last {
					worker.TimestampDrops++
					continue
				}
				slot.seen, slot.last = true, stamp
				ordinal := seq / uint64(len(slots))
				value := plan.catalog.gauge.Value(seq)
				if slot.kind == metrics.CounterKind {
					value = plan.catalog.counter.Value(ordinal)
				}
				if len(slot.series.Samples) == 0 {
					touched = append(touched, index)
				}
				slot.series.Samples = append(slot.series.Samples, metrics.RemoteSample{TimestampMS: stamp, Value: value})
				worker.Generated++
				count++
			}
			if count == 0 {
				continue
			}
			var send func(context.Context) (engine.ExportResult, error)
			if otlp != nil {
				req := scalarOTLPRequest(cfg.Metadata.Name, started, slots, touched)
				send = func(ctx context.Context) (engine.ExportResult, error) { return otlp.SendMetrics(ctx, req, count) }
			} else {
				for _, index := range touched {
					batch = append(batch, slots[index].series)
				}
				data, err := encoder.Encode(payload[:0], batch)
				clear(batch)
				batch = batch[:0]
				if err != nil {
					return err
				}
				payload = data
				send = func(ctx context.Context) (engine.ExportResult, error) { return sink.Send(ctx, data, count) }
			}
			for _, index := range touched {
				slots[index].series.Samples = slots[index].series.Samples[:0]
			}
			touched = touched[:0]
			attempt, err := exporter.ExportWithRetry(ctx, policy, send)

			worker.Attempts += attempt.Attempts
			worker.Bytes += attempt.BytesAcrossTries
			worker.Accepted += uint64(attempt.Result.Accepted)
			worker.Rejected += uint64(attempt.Result.Rejected)
			worker.Unknown += uint64(attempt.Result.Unknown)
			if err != nil {
				return err
			}
		}
		return nil
	}
	if monitor != nil {
		base := handler
		handler = func(ctx context.Context, job scheduler.Batch) error {
			started := time.Now()
			before := worker
			err := base(ctx, job)
			monitor.Work(worker.Generated-before.Generated, uint64(worker.Attempts-before.Attempts),
				worker.Accepted-before.Accepted, worker.Rejected-before.Rejected, worker.Unknown-before.Unknown, worker.Bytes-before.Bytes, time.Since(started))
			return err
		}
	}

	_, err = engine.RunLifecycle(ctx, queue, []engine.Handler[scheduler.Batch]{handler}, cfg.Runtime.ShutdownTimeout, engine.LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			return scheduler.Run(ctx, scheduler.Settings{Duration: cfg.Runtime.Duration, Resolution: min(cfg.Scheduler.Resolution, plan.pipeline.Batch.FlushInterval), MaxCatchup: min(cfg.Scheduler.MaxCatchupBurst, plan.queueSize)}, plan.profile, nil,
				func(ctx context.Context, job scheduler.Batch) (int, error) {
					admission, err := queue.Push(ctx, job, int64(job.Count)*jobReservationBytes)
					if admission.Accepted {
						result.Evicted += uint64(admission.DroppedBytes) / jobReservationBytes
						return job.Count, err
					}
					if plan.pipeline.Queue.Policy != "fail" && errors.Is(err, engine.ErrQueueBudget) {
						return 0, nil
					}
					return 0, err
				}, func(t scheduler.Tick) {
					result.Scheduled += t.Planned
					result.Missed += t.Missed
					if monitor != nil {
						items, bytes := queue.Depth()
						monitor.Schedule(t.Planned, uint64(t.Admitted), t.Missed, result.Evicted-lastEvicted, items, bytes, t.Lag)
						lastEvicted = result.Evicted
					}
				})
		},
		Close: closeSink,
	})
	result.Generated, result.Accepted, result.Rejected, result.Unknown = worker.Generated, worker.Accepted, worker.Rejected, worker.Unknown
	result.TimestampDrops, result.Attempts, result.Bytes = worker.TimestampDrops, worker.Attempts, worker.Bytes
	result.Remaining = result.Scheduled - result.Missed - result.Evicted - result.TimestampDrops - result.Accepted - result.Rejected - result.Unknown
	return result, err
}
