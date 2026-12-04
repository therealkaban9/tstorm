package localrun

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"time"

	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	otlp "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"tstorm/internal/config"
	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/observability"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/traces"
)

type tracePlan struct {
	pipeline                     config.Pipeline
	target                       config.Exporter
	generator                    traces.Generator
	profile                      scheduler.LoadProfile
	queueSize, maxBytes, workers int
}

var traceOperations = map[string]traces.Operation{
	"http":       {Service: "gateway", Name: "GET /items"},
	"grpc":       {Service: "orders", Name: "Orders/Get"},
	"postgresql": {Service: "postgresql", Name: "SELECT orders"},
	"mysql":      {Service: "mysql", Name: "SELECT orders"},
	"mongodb":    {Service: "mongodb", Name: "find orders"},
	"valkey":     {Service: "valkey", Name: "GET order"},
	"redis":      {Service: "redis", Name: "GET order"},
	"kafka":      {Service: "kafka", Name: "publish orders"},
}

// SpanProviders lists synthetic operation providers recognized by the trace runner.
func SpanProviders() []string { return slices.Sorted(maps.Keys(traceOperations)) }

func makeTracePlan(cfg config.Scenario) (tracePlan, error) {
	if err := config.Validate(cfg); err != nil {
		return tracePlan{}, err
	}
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "traces" || cfg.Pipelines[0].RateUnit != "traces_per_second" {
		return tracePlan{}, fmt.Errorf("run traces requires one pipeline in traces_per_second")
	}
	p := cfg.Pipelines[0]
	if len(p.Exporters) != 1 || p.Fanout != (config.Fanout{}) {
		return tracePlan{}, fmt.Errorf("run traces requires one exporter")
	}
	target := cfg.Exporters[p.Exporters[0]]
	if target.Type != "discard" && target.Type != "otlp_grpc" && target.Type != "otlp_http" {
		return tracePlan{}, fmt.Errorf("run traces supports discard, otlp_grpc and otlp_http")
	}
	if (target.Encoding != "" && target.Encoding != "protobuf") || (target.Compression != "" &&
		(target.Type != "otlp_grpc" || target.Compression != "gzip")) {
		return tracePlan{}, fmt.Errorf("unsupported trace encoding or compression")
	}
	if cfg.Report.Enabled {
		return tracePlan{}, fmt.Errorf("run traces supports the final stderr summary")
	}
	g := cfg.Generators[p.Generator]
	t := g.Topology
	if t.Type == "" {
		t = config.Topology{Type: "random_tree", MinDepth: 1, MaxDepth: 3, MinSpans: 1, MaxSpans: 8, MaxChildren: 4}
	}
	opts := traces.Options{Seed: uint64(cfg.Runtime.Seed), Topology: t.Type, MinDepth: t.MinDepth, MaxDepth: t.MaxDepth, MinSpans: t.MinSpans, MaxSpans: t.MaxSpans, MaxChildren: t.MaxChildren,
		Duration: 10 * time.Millisecond, ErrorRate: g.ErrorRate, MinEvents: g.Events.MinCount, MaxEvents: g.Events.MaxCount, LinkProbability: g.Links.Probability}
	if namespace := cfg.Runtime.TraceNamespace; namespace != "" {
		digest := sha256.Sum256(fmt.Appendf(nil, "%d/%q/%q", cfg.Runtime.Seed, p.Name, namespace))
		opts.IDPrefix = max(1, binary.BigEndian.Uint64(digest[:]))
		opts.Seed = opts.IDPrefix
	}

	if len(g.Providers) == 0 {
		opts.Operations = append(opts.Operations, traceOperations["http"])
	}
	for _, p := range g.Providers {
		op, ok := traceOperations[p.Type]
		if !ok {
			return tracePlan{}, fmt.Errorf("unsupported trace provider %q", p.Type)
		}
		opts.Operations = append(opts.Operations, op)
		opts.Weights = append(opts.Weights, p.Weight)
	}
	size, err := config.ByteSize(p.Batch.MaxBytes)
	estimatedSpanBytes := int64(256 + 48*g.Events.MaxCount)
	if err != nil || size > math.MaxInt32 || size < estimatedSpanBytes || int64(t.MaxSpans) > size/estimatedSpanBytes {
		return tracePlan{}, fmt.Errorf("maximum trace size exceeds batch byte budget")
	}
	queueBytes, err := config.ByteSize(p.Queue.MaxBytes)
	if err != nil {
		return tracePlan{}, err
	}
	mem, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil {
		return tracePlan{}, err
	}
	workers := cfg.Runtime.Workers
	if p.Workers != nil {
		workers = *p.Workers
	}
	queueSize := int(min(int64(p.Queue.Capacity), min(queueBytes, mem/4)/jobReservationBytes))
	if queueSize == 0 || size > mem/4/int64(workers) {
		return tracePlan{}, fmt.Errorf("trace queues or workers exceed memory budget")
	}
	if cfg.Scheduler.Mode == "closed_loop" && (p.Batch.MaxItems > queueSize/workers || workers > cfg.Transport.MaxInFlight) {
		return tracePlan{}, fmt.Errorf("closed-loop traces require one queued batch per worker and max_in_flight >= workers")
	}

	generator, err := traces.New(opts)
	if err != nil {
		return tracePlan{}, err
	}
	profiles, err := config.BuildProfiles(cfg)
	if err != nil {
		return tracePlan{}, err
	}
	profile := profiles[p.Profile]
	if cfg.Runtime.TraceReplicas > 1 {
		integrator, ok := profile.(scheduler.Integrator)
		if !ok || cfg.Scheduler.Mode != "open_loop" {
			return tracePlan{}, fmt.Errorf("trace_replicas requires an integrable open-loop profile")
		}
		profile = replicaProfile{profile, integrator, float64(cfg.Runtime.TraceReplicas)}
	}
	return tracePlan{p, target, generator, profile, queueSize, int(size), workers}, nil
}

// CheckTraces validates the standalone trace pipeline without opening sockets.
func CheckTraces(cfg config.Scenario) error { _, err := makeTracePlan(cfg); return err }

type traceSink interface {
	SendTraces(context.Context, *otlp.ExportTraceServiceRequest, int) (engine.ExportResult, error)
	Close(context.Context) error
}

type discardTraces struct{}

func (discardTraces) SendTraces(ctx context.Context, _ *otlp.ExportTraceServiceRequest, count int) (engine.ExportResult, error) {
	return exporter.Discard{}.Send(ctx, nil, count)
}
func (discardTraces) Close(context.Context) error { return nil }

func configuredTLS(options *config.TLS) (*tls.Config, error) {
	if options == nil || !options.Enabled {
		return nil, nil
	}
	settings := &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: options.InsecureSkipVerify}
	if options.CAFile == "" {
		return settings, nil
	}
	data, err := os.ReadFile(options.CAFile)
	if err != nil {
		return nil, fmt.Errorf("read exporter CA: %w", err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("load system roots: %w", err)
	}
	if !roots.AppendCertsFromPEM(data) {
		return nil, fmt.Errorf("exporter CA file contains no certificates")
	}
	settings.RootCAs = roots
	return settings, nil
}

func openTraceSink(plan tracePlan, transport config.Transport) (traceSink, error) {
	target := plan.target
	if target.Type == "discard" {
		return discardTraces{}, nil
	}
	return openOTLPSink(target, transport, plan.maxBytes)
}

type otlpSink interface {
	SendMetrics(context.Context, *metricspb.ExportMetricsServiceRequest, int) (engine.ExportResult, error)
	traceSink
	logsOTLPSink
}

func openOTLPSink(target config.Exporter, transport config.Transport, maxBytes int) (otlpSink, error) {
	tlsConfig, err := configuredTLS(target.TLS)
	if err != nil {
		return nil, err
	}
	var token string
	if target.Auth != nil {
		token = target.Auth.Token()
	}
	if target.Type == "otlp_grpc" {
		return exporter.NewGRPC(exporter.GRPCOptions{Endpoint: target.Endpoint, Timeout: transport.Timeout, Keepalive: transport.Keepalive,
			MaxInFlight: transport.MaxInFlight, MaxMessageBytes: maxBytes, TLSConfig: tlsConfig,
			Insecure: target.TLS != nil && !target.TLS.Enabled, BearerToken: token, Gzip: target.Compression == "gzip"})
	}
	headers := make(http.Header)
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	return exporter.NewOTLPHTTP(exporter.HTTPOptions{Endpoint: target.Endpoint, Timeout: transport.Timeout, DialTimeout: transport.Timeout,
		IdleTimeout: max(transport.Keepalive, time.Second), MaxInFlight: transport.MaxInFlight, MaxResponseBytes: 64 << 10, Header: headers,
		TLSConfig: tlsConfig, HTTP2: true}, maxBytes)
}

type TraceResult struct {
	Mode          string  `json:"scheduler_mode"`
	ElapsedMS     int64   `json:"elapsed_ms"`
	TraceRate     float64 `json:"generated_traces_per_second"`
	RequestRate   float64 `json:"export_attempts_per_second"`
	Remaining     uint64  `json:"remaining_traces"`
	DrainTimedOut bool    `json:"drain_timed_out"`
	Scheduled     uint64  `json:"scheduled_traces"`
	Generated     uint64  `json:"generated_traces"`
	Missed        uint64  `json:"missed_traces"`
	Evicted       uint64  `json:"evicted_traces"`
	Spans         uint64  `json:"generated_spans"`
	Accepted      uint64  `json:"accepted_spans"`
	Rejected      uint64  `json:"rejected_spans"`
	Unknown       uint64  `json:"unknown_spans"`
	Attempts      int     `json:"export_attempts"`
	Bytes         uint64  `json:"bytes"`
}

type traceWorker struct {
	workspace traces.Workspace
	result    TraceResult
	scratch   []traces.Span
}

// RunTraces generates traces and exports typed OTLP batches.
func RunTraces(ctx context.Context, cfg config.Scenario) (TraceResult, error) {
	return runTraces(ctx, cfg, nil)
}

func runTraces(ctx context.Context, cfg config.Scenario, budget *engine.QueueBudget) (result TraceResult, runErr error) {
	started := time.Now()
	result.Mode = cfg.Scheduler.Mode
	defer func() {
		elapsed := time.Since(started)
		result.ElapsedMS = elapsed.Milliseconds()
		if elapsed > 0 {
			result.TraceRate = float64(result.Generated) / elapsed.Seconds()
			result.RequestRate = float64(result.Attempts) / elapsed.Seconds()
		}
		if runErr == nil {
			runErr = checkTraceResult(result, cfg.Runtime.TraceChecks)
		}
	}()
	plan, err := makeTracePlan(cfg)
	if err != nil {
		return result, err
	}
	queue, err := engine.NewQueueWithBudget[scheduler.Batch](plan.queueSize, int64(plan.queueSize)*jobReservationBytes, engine.QueuePolicy(plan.pipeline.Queue.Policy), budget)
	if err != nil {
		return result, err
	}
	sink, err := openTraceSink(plan, cfg.Transport)
	if err != nil {
		return result, err
	}
	policy := exporter.RetryPolicy{MaxAttempts: 1}
	if r := cfg.Transport.Retry; r.Enabled {
		policy = exporter.RetryPolicy{MaxAttempts: r.MaxAttempts, InitialBackoff: r.InitialBackoff, MaxBackoff: r.MaxBackoff, Jitter: r.Jitter, RetryUnknown: r.RetryUnknown}
	}
	monitor := observability.FromContext(ctx, plan.pipeline.Name)
	if plan.target.Type != "discard" {
		ctx = monitor.WithTransport(ctx)
	}
	monitor.Workers(plan.workers)
	defer monitor.Workers(0)
	var lastEvicted uint64
	logger, _ := ctx.Value(traceLoggerKey{}).(*slog.Logger)
	nextProgress := started.Add(cfg.Runtime.TraceProgress)
	lastProgress := started
	var lastGenerated, lastAttempts uint64
	workers := make([]traceWorker, plan.workers)
	handlers := make([]engine.Handler[scheduler.Batch], plan.workers)
	var completed chan struct{}
	if cfg.Scheduler.Mode == "closed_loop" {
		completed = make(chan struct{}, plan.workers)
	}

	for i := range handlers {
		worker := &workers[i]
		handlers[i] = func(ctx context.Context, job scheduler.Batch) (err error) {
			if completed != nil {
				defer func() {
					if err == nil {
						completed <- struct{}{}
					}
				}()
			}
			if monitor == nil {
				return worker.process(ctx, job, plan, sink, policy)
			}
			started := time.Now()
			before := worker.result
			err = worker.process(ctx, job, plan, sink, policy)
			after := worker.result
			monitor.Work(after.Generated-before.Generated, uint64(after.Attempts-before.Attempts),
				after.Accepted-before.Accepted, after.Rejected-before.Rejected, after.Unknown-before.Unknown, after.Bytes-before.Bytes, time.Since(started))
			return err
		}
	}
	shutdown, err := engine.RunLifecycle(ctx, queue, handlers, cfg.Runtime.ShutdownTimeout, engine.LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			submit := func(ctx context.Context, job scheduler.Batch) (int, error) {
				admission, err := queue.Push(ctx, job, int64(job.Count)*jobReservationBytes)
				if admission.Accepted {
					result.Evicted += uint64(admission.DroppedBytes) / jobReservationBytes
					return job.Count, err
				}
				if plan.pipeline.Queue.Policy != "fail" && errors.Is(err, engine.ErrQueueBudget) {
					return 0, nil
				}
				return 0, err
			}
			observe := func(t scheduler.Tick) {
				result.Scheduled += t.Planned
				result.Missed += t.Missed
				if monitor != nil {
					items, bytes := queue.Depth()
					monitor.Schedule(t.Planned, uint64(t.Admitted), t.Missed, result.Evicted-lastEvicted, items, bytes, t.Lag)
					lastEvicted = result.Evicted
				}
				if logger != nil && monitor != nil && cfg.Runtime.TraceProgress > 0 {
					now := time.Now()
					if !now.Before(nextProgress) {
						generated, attempts, accepted, rejected, unknown := monitor.Delivery()
						window := now.Sub(lastProgress).Seconds()
						items, bytes := queue.Depth()
						logger.InfoContext(ctx, "trace workload progress", "scenario", cfg.Metadata.Name, "instance", cfg.Runtime.TraceNamespace,
							"generated_traces", generated, "generated_traces_per_second", float64(generated-lastGenerated)/window,
							"export_attempts_per_second", float64(attempts-lastAttempts)/window, "accepted_spans", accepted,
							"rejected_spans", rejected, "unknown_spans", unknown, "dropped_traces", result.Missed+result.Evicted,
							"queue_batches", items, "queue_bytes", bytes, "mode", cfg.Scheduler.Mode, "profile", plan.pipeline.Profile)
						nextProgress, lastProgress = now.Add(cfg.Runtime.TraceProgress), now
						lastGenerated, lastAttempts = generated, attempts
					}
				}
			}
			if completed != nil {
				return scheduler.RunClosedLoop(ctx, cfg.Runtime.Duration, plan.workers, plan.pipeline.Batch.MaxItems, completed, submit, observe)
			}
			return scheduler.Run(ctx, scheduler.Settings{Duration: cfg.Runtime.Duration, Resolution: min(cfg.Scheduler.Resolution, plan.pipeline.Batch.FlushInterval),
				MaxCatchup: min(cfg.Scheduler.MaxCatchupBurst, plan.queueSize)}, plan.profile, nil, submit, observe)
		},
		Close: sink.Close,
	})
	result.DrainTimedOut = shutdown.TimedOut
	result.Remaining = uint64(shutdown.DroppedBytes) / jobReservationBytes
	for _, w := range workers {
		result.Generated += w.result.Generated
		result.Spans += w.result.Spans
		result.Accepted += w.result.Accepted
		result.Rejected += w.result.Rejected
		result.Unknown += w.result.Unknown
		result.Attempts += w.result.Attempts
		result.Bytes += w.result.Bytes
	}
	return result, err
}

func (w *traceWorker) process(ctx context.Context, job scheduler.Batch, plan tracePlan, sink traceSink, policy exporter.RetryPolicy) error {
	request := &otlp.ExportTraceServiceRequest{}
	count, size, items := 0, 0, 0
	flush := func() error {
		if count == 0 {
			return nil
		}
		attempt := 0
		monitor := observability.TransportFrom(ctx)
		report, err := exporter.ExportWithRetry(ctx, policy, func(ctx context.Context) (engine.ExportResult, error) {
			result, err := sink.SendTraces(ctx, request, count)
			if monitor != nil {
				monitor.Attempt(attempt > 0, errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded, errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled, err == nil && result.Rejected > 0, err != nil)
				attempt++
			}
			return result, err
		})
		w.result.Accepted += uint64(report.Result.Accepted)
		w.result.Rejected += uint64(report.Result.Rejected)
		w.result.Unknown += uint64(report.Result.Unknown)
		w.result.Attempts += report.Attempts
		w.result.Bytes += report.BytesAcrossTries
		clear(request.ResourceSpans)
		request.ResourceSpans = request.ResourceSpans[:0]
		count, size, items = 0, 0, 0
		return err
	}
	for i := range job.Count {
		if err := ctx.Err(); err != nil {
			return err
		}
		trace := w.workspace.Generate(plan.generator, w.scratch[:0], job.Sequence+uint64(i), job.Timestamp)
		w.scratch = trace.Spans
		w.result.Generated++
		w.result.Spans += uint64(len(trace.Spans))
		var encoded otlp.ExportTraceServiceRequest
		if plan.target.Type != "discard" {
			encoded.ResourceSpans = traces.AppendOTLP(nil, trace)
		}
		payload := proto.Size(&encoded)
		if payload > plan.maxBytes {
			w.result.Rejected += uint64(len(trace.Spans))
			return fmt.Errorf("generated trace exceeds batch limit")
		}
		if size+payload > plan.maxBytes || items == plan.pipeline.Batch.MaxItems {
			if err := flush(); err != nil {
				return err
			}
		}
		request.ResourceSpans = append(request.ResourceSpans, encoded.ResourceSpans...)
		count += len(trace.Spans)
		items++
		size += payload
	}
	return flush()
}
