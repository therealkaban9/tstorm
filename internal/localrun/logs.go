package localrun

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/observability"
	"tstorm/internal/report"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/logs"
)

const jobReservationBytes = 64

var messages = [...]string{
	"request completed", "task acknowledged", "scheduled job finished", "service heartbeat",
}

// Result separates scheduled load, misses, completed exports and unfinished work.
type Result struct {
	report.Metadata
	Resources         report.Resources `json:"resources"`
	SchedulerMode     string           `json:"scheduler_mode"`
	RateUnit          string           `json:"rate_unit"`
	TargetRate        *float64         `json:"target_rate,omitempty"`
	AchievedRate      float64          `json:"achieved_rate"`
	GeneratedRate     float64          `json:"generated_rate"`
	ExportAttemptRate float64          `json:"export_attempt_rate"`
	Enqueued          uint64           `json:"enqueued"`
	ExportAttempts    uint64           `json:"export_attempts"`
	QueuePeakBatches  int              `json:"queue_peak_batches"`
	QueuePeakBytes    int64            `json:"queue_peak_bytes"`
	SchedulerLagNS    int64            `json:"scheduler_lag_max_ns"`
	ExportP50NS       uint64           `json:"export_p50_upper_ns"`
	ExportP95NS       uint64           `json:"export_p95_upper_ns"`
	ExportP99NS       uint64           `json:"export_p99_upper_ns"`
	Scheduled         uint64           `json:"scheduled"`
	Generated         uint64           `json:"generated"`
	Rejected          uint64           `json:"rejected"`
	Accepted          uint64           `json:"accepted"`
	Unknown           uint64           `json:"unknown"`
	Missed            uint64           `json:"missed"`
	Evicted           uint64           `json:"evicted"`
	Remaining         uint64           `json:"remaining"`
	Bytes             uint64           `json:"bytes"`
}

type localPlan struct {
	closedLoop    bool
	styles        logs.Styles
	severities    logs.Styles
	messageSizer  logs.MessageSizer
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
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "logs" {
		return localPlan{}, fmt.Errorf("local logs run requires one logs pipeline")
	}
	p := cfg.Pipelines[0]
	if len(p.Exporters) != 1 || p.Fanout != (config.Fanout{}) {
		return localPlan{}, fmt.Errorf("local logs run requires one exporter")
	}
	dest := cfg.Exporters[p.Exporters[0]]
	otlp := isOTLPLogExporter(dest.Type)
	syslog := dest.Type == "syslog_tcp" || dest.Type == "syslog_udp"
	network := dest.Type == "victoria_logs_jsonline" || otlp || syslog
	if !network && !slices.Contains([]string{"discard", "stdout", "file"}, dest.Type) {
		return localPlan{}, fmt.Errorf("run logs supports discard, stdout, file, VictoriaLogs, OTLP and syslog TCP/UDP")
	}
	encoding := "ndjson"
	if otlp {
		encoding = "protobuf"
	} else if syslog {
		encoding = "syslog"
	}
	gzipAllowed := dest.Type == "victoria_logs_jsonline" || dest.Type == "otlp_grpc"
	if (dest.Encoding != "" && dest.Encoding != encoding) || (dest.Compression != "" && (!gzipAllowed || dest.Compression != "gzip")) {
		return localPlan{}, fmt.Errorf("unsupported log encoding or compression")
	}
	if dest.Type == "file" && cfg.Report.Enabled && cfg.Report.Output != "" && sameFile(dest.Path, cfg.Report.Output) {
		return localPlan{}, fmt.Errorf("log exporter and report must use different files")
	}
	g := cfg.Generators[p.Generator]
	if syslog {
		for _, style := range g.Styles {
			if style.Name != "syslog" {
				return localPlan{}, fmt.Errorf("syslog exporters require the syslog style")
			}
		}
		if g.MessageSize != (config.MessageSize{}) {
			return localPlan{}, fmt.Errorf("syslog exporters require the default message size")
		}
	}
	if g.Stacktrace != (config.Stacktrace{}) ||
		g.Attributes != (config.Attributes{}) || g.Multiline != (config.Multiline{}) {
		return localPlan{}, fmt.Errorf("local logs run supports the default stacktrace, attributes and multiline options")
	}
	if cfg.Transport.Retry.Enabled && !network {
		return localPlan{}, fmt.Errorf("local log exporters do not support retries")
	}
	weights := make([]logs.StyleWeight, 0, len(g.Styles))
	for _, style := range g.Styles {
		weights = append(weights, logs.StyleWeight{Name: style.Name, Weight: style.Weight})
	}
	styles, err := logs.NewStyles(weights)
	if err != nil {
		return localPlan{}, err
	}

	severities, err := logs.NewSeverities(g.Severity)
	if err != nil {
		return localPlan{}, err
	}

	size := g.MessageSize
	sizer, err := logs.NewMessageSizer(size.Distribution, size.MinBytes, size.MaxBytes, size.MeanBytes, size.MedianBytes)
	if err != nil {
		return localPlan{}, err
	}
	if size.MaxBytes > 0 {
		for _, style := range g.Styles {
			if style.Name != "json" {
				return localPlan{}, fmt.Errorf("message_size requires the json log style")
			}
		}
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
	// Bound room for framing, the timestamp, and the escaped service name.
	if size.MaxBytes > 0 && int64(size.MaxBytes) > batchBytes-256-6*int64(len(cfg.Metadata.Name)) {
		return localPlan{}, fmt.Errorf("message_size leaves insufficient space for record framing within the batch")
	}

	memoryBudget, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil {
		return localPlan{}, err
	}
	workers := cfg.Runtime.Workers
	if p.Workers != nil {
		workers = *p.Workers
	}
	closedLoop := cfg.Scheduler.Mode == "closed_loop"
	if closedLoop && p.Batch.MaxItems > queueRecords/workers {
		return localPlan{}, fmt.Errorf("closed-loop queue must reserve one full batch per worker")
	}

	// The mutable batch can hold at most one overflow record before a flush.
	if batchBytes > math.MaxInt || batchBytes > ((memoryBudget-int64(queueRecords)*jobReservationBytes)/int64(workers)-int64(size.MaxBytes))/2 {
		return localPlan{}, fmt.Errorf("worker buffers exceed the configured memory budget")
	}
	return localPlan{
		closedLoop: closedLoop, styles: styles, severities: severities, messageSizer: sizer,
		scheduler: scheduler.Settings{
			Duration: cfg.Runtime.Duration, Resolution: min(cfg.Scheduler.Resolution, p.Batch.FlushInterval),
			MaxCatchup: min(cfg.Scheduler.MaxCatchupBurst, queueRecords),
		},
		profile: profiles[p.Profile], queueRecords: queueRecords, pipeline: p, exporter: dest,
		workers: workers, maxBatchBytes: int(batchBytes),
	}, nil
}

func sameFile(first, second string) bool {
	a, errA := filepath.Abs(first)
	b, errB := filepath.Abs(second)
	if errA == nil && errB == nil && a == b {
		return true
	}
	firstInfo, errA := os.Stat(first)
	secondInfo, errB := os.Stat(second)
	return errA == nil && errB == nil && os.SameFile(firstInfo, secondInfo)
}

// CheckLogs checks local mode without allocating worker buffers or opening sinks.
func CheckLogs(cfg config.Scenario) error {
	_, err := makePlan(cfg)
	return err
}

// RunLogs executes the currently supported local JSON log pipeline.
func RunLogs(ctx context.Context, cfg config.Scenario, stdout io.Writer) (result Result, err error) {
	return runLogs(ctx, cfg, stdout, nil)
}

func runLogs(ctx context.Context, cfg config.Scenario, stdout io.Writer, budget *engine.QueueBudget) (result Result, err error) {
	plan, err := makePlan(cfg)
	if err != nil {
		return result, err
	}
	effective, err := config.Render(cfg)
	if err != nil {
		return result, err
	}
	started := time.Now()
	result.Metadata = report.NewMetadata(cfg.Metadata.Name, cfg.Runtime.Seed, effective, started)
	result.RateUnit = plan.pipeline.RateUnit
	result.SchedulerMode = cfg.Scheduler.Mode
	if configured := cfg.Profiles[plan.pipeline.Profile]; !plan.closedLoop && configured.Type == "constant" {
		result.TargetRate = &configured.Rate
	}
	result.Resources.Observe()
	var shutdown engine.Shutdown
	defer func() {
		finished := time.Now()
		result.Finish(finished, err, shutdown.TimedOut)
		if elapsed := finished.Sub(started).Seconds(); elapsed > 0 {
			result.AchievedRate = float64(result.Accepted) / elapsed
			result.GeneratedRate = float64(result.Generated) / elapsed
			result.ExportAttemptRate = float64(result.ExportAttempts) / elapsed
		}
		result.Resources.Observe()
		if cfg.Report.Enabled && cfg.Report.Output != "" {
			if writeErr := report.WriteFile(cfg.Report.Output, result); writeErr != nil {
				err = errors.Join(err, writeErr)
				result.Finish(finished, err, shutdown.TimedOut)
			}
		}
	}()
	queue, err := engine.NewQueueWithBudget[scheduler.Batch](plan.queueRecords, int64(plan.queueRecords)*jobReservationBytes, engine.QueuePolicy(plan.pipeline.Queue.Policy), budget)
	if err != nil {
		return result, err
	}
	var sink engine.EncodedSink
	var typed logsOTLPSink
	var closeSink func(context.Context) error
	if isOTLPLogExporter(plan.exporter.Type) {
		typed, err = openOTLPSink(plan.exporter, cfg.Transport, plan.maxBatchBytes)
		if err != nil {
			return result, err
		}
		closeSink = typed.Close
	} else {
		sink, err = openLogSink(plan.exporter, cfg.Transport, stdout, plan.workers)
		if err != nil {
			return result, err
		}
		closeSink = sink.Close
	}
	writeGate := make(chan struct{}, 1)
	send := func(ctx context.Context, data []byte, count int) (engine.ExportResult, error) {
		if plan.exporter.Type == "stdout" || plan.exporter.Type == "file" {
			select {
			case writeGate <- struct{}{}:
				defer func() { <-writeGate }()
			case <-ctx.Done():
				return engine.ExportResult{}, ctx.Err()
			}
		}
		return sink.Send(ctx, data, count)
	}
	var retry *exporter.RetryPolicy
	if p := cfg.Transport.Retry; p.Enabled {
		retry = &exporter.RetryPolicy{MaxAttempts: p.MaxAttempts, InitialBackoff: p.InitialBackoff, MaxBackoff: p.MaxBackoff, Jitter: p.Jitter, RetryUnknown: p.RetryUnknown}
	}
	workers := make([]logWorker, plan.workers)
	handlers := make([]engine.Handler[scheduler.Batch], plan.workers)
	monitor := observability.FromContext(ctx, plan.pipeline.Name)
	monitor.Workers(plan.workers)
	defer monitor.Workers(0)
	var completed chan struct{}
	if plan.closedLoop {
		completed = make(chan struct{}, plan.workers)
	}

	var lastEvicted uint64
	for i := range workers {
		workers[i] = logWorker{
			styles: plan.styles, severities: plan.severities, messageSizer: plan.messageSizer, retry: retry, gzipEnabled: plan.exporter.Compression == "gzip", service: cfg.Metadata.Name, seed: uint64(cfg.Runtime.Seed), maxItems: plan.pipeline.Batch.MaxItems,
			maxBytes: plan.maxBatchBytes, interval: plan.pipeline.Batch.FlushInterval, send: send,
			syslogType: syslogExporter(plan.exporter.Type),
		}
		if plan.exporter.Type == "syslog_udp" {
			workers[i].maxItems = 1
		}
		worker := &workers[i]
		handle := worker.process
		if typed != nil {
			handle = func(ctx context.Context, job scheduler.Batch) error { return worker.processOTLP(ctx, job, typed) }
		}
		if monitor != nil {
			base := handle
			handle = func(ctx context.Context, job scheduler.Batch) error {
				started := time.Now()
				g, a, y, r, u, b := worker.generated, worker.attempts, worker.accepted, worker.rejected, worker.unknown, worker.bytes
				err := base(ctx, job)
				monitor.Work(worker.generated-g, worker.attempts-a, worker.accepted-y, worker.rejected-r, worker.unknown-u, worker.bytes-b, time.Since(started))
				return err
			}
		}
		if completed != nil {
			base := handle
			handle = func(ctx context.Context, job scheduler.Batch) error {
				if err := base(ctx, job); err != nil {
					return err
				}
				// A slot cannot be replaced until this completion is consumed.
				completed <- struct{}{}
				return nil
			}
		}
		handlers[i] = handle
	}
	nextSample := started.Add(cfg.Report.Interval)
	shutdown, err = engine.RunLifecycle(ctx, queue, handlers, cfg.Runtime.ShutdownTimeout, engine.LifecycleHooks{
		Schedule: func(ctx context.Context) error {
			submit := func(ctx context.Context, job scheduler.Batch) (int, error) {
				admission, err := queue.Push(ctx, job, int64(job.Count)*jobReservationBytes)
				if admission.Accepted {
					result.Evicted += uint64(admission.DroppedBytes) / jobReservationBytes
					return job.Count, err
				}
				// The scheduler accounts for dropped incoming work as missed.
				if plan.pipeline.Queue.Policy != "fail" && errors.Is(err, engine.ErrQueueBudget) {
					return 0, nil
				}
				return 0, err
			}
			observe := func(tick scheduler.Tick) {
				result.Scheduled += tick.Planned
				if monitor != nil {
					items, bytes := queue.Depth()
					monitor.Schedule(tick.Planned, uint64(tick.Admitted), tick.Missed, result.Evicted-lastEvicted, items, bytes, tick.Lag)
					lastEvicted = result.Evicted
				}
				result.Missed += tick.Missed
				result.Enqueued += uint64(tick.Admitted)
				result.SchedulerLagNS = max(result.SchedulerLagNS, tick.Lag.Nanoseconds())
				if cfg.Report.Enabled && !time.Now().Before(nextSample) {
					result.Resources.Observe()
					nextSample = time.Now().Add(cfg.Report.Interval)
				}
			}
			if plan.closedLoop {
				return scheduler.RunClosedLoop(ctx, plan.scheduler.Duration, plan.workers, plan.pipeline.Batch.MaxItems, completed, submit, observe)
			}
			return scheduler.Run(ctx, plan.scheduler, plan.profile, nil, submit, observe)
		},
		Close: closeSink,
	})
	var latency report.Latency
	for i := range workers {
		worker := &workers[i]
		result.Generated += worker.generated
		result.Accepted += worker.accepted
		result.Rejected += worker.rejected
		result.Unknown += worker.unknown
		result.Bytes += worker.bytes
		result.ExportAttempts += worker.attempts
		latency.Merge(worker.latency)
	}
	result.QueuePeakBatches, result.QueuePeakBytes = queue.HighWater()
	result.ExportP50NS = latency.QuantileUpperNS(50)
	result.ExportP95NS = latency.QuantileUpperNS(95)
	result.ExportP99NS = latency.QuantileUpperNS(99)
	result.Remaining = result.Scheduled - result.Missed - result.Evicted - result.Accepted - result.Rejected - result.Unknown
	return result, err
}

func openLogSink(spec config.Exporter, transport config.Transport, stdout io.Writer, workers int) (engine.EncodedSink, error) {
	switch spec.Type {
	case "discard":
		return exporter.Discard{}, nil
	case "stdout":
		return exporter.NewWriter(stdout), nil
	case "file":
		return exporter.NewFile(spec.Path)
	case "syslog_tcp":
		return exporter.NewSyslogTCP(spec.Endpoint, transport.Timeout, transport.Keepalive, min(workers, transport.MaxInFlight))
	case "syslog_udp":
		return exporter.NewSyslogUDP(spec.Endpoint, transport.Timeout, min(workers, transport.MaxInFlight))
	case "victoria_logs_jsonline":
		return openVictoriaLogs(spec, transport)
	default:
		return nil, fmt.Errorf("unsupported local log exporter")
	}
}

func openVictoriaLogs(spec config.Exporter, transport config.Transport) (*exporter.HTTP, error) {
	headers := make(http.Header)
	headers.Set("Content-Type", "application/stream+json")
	headers.Set("VL-Msg-Field", "message")
	headers.Set("VL-Time-Field", "timestamp")
	headers.Set("VL-Stream-Fields", "service")
	if spec.Compression == "gzip" {
		headers.Set("Content-Encoding", "gzip")
	}
	if spec.Auth != nil {
		headers.Set("Authorization", "Bearer "+spec.Auth.Token())
	}
	settings, err := configuredTLS(spec.TLS)
	if err != nil {
		return nil, err
	}
	return exporter.NewHTTP(exporter.HTTPOptions{Endpoint: spec.Endpoint, Timeout: transport.Timeout, DialTimeout: transport.Timeout,
		IdleTimeout: max(transport.Keepalive, time.Second), MaxInFlight: transport.MaxInFlight, MaxResponseBytes: 64 << 10,
		Header: headers, TLSConfig: settings, HTTP2: true})
}

func syslogExporter(kind string) string {
	switch kind {
	case "syslog_tcp", "syslog_udp":
		return kind
	default:
		return ""
	}
}

type logWorker struct {
	syslogType                                    string
	messageSizer                                  logs.MessageSizer
	severities                                    logs.Styles
	retry                                         *exporter.RetryPolicy
	gzipEnabled                                   bool
	compressor                                    *gzip.Writer
	compressed                                    bytes.Buffer
	styles                                        logs.Styles
	body                                          []byte
	service                                       string
	seed                                          uint64
	maxItems, maxBytes                            int
	interval                                      time.Duration
	send                                          func(context.Context, []byte, int) (engine.ExportResult, error)
	buffer                                        []byte
	generated, accepted, rejected, unknown, bytes uint64
	attempts                                      uint64
	latency                                       report.Latency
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
		previous := len(w.buffer)
		data, err := w.appendRecord(sequence, job.Timestamp)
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

func (w *logWorker) appendRecord(sequence uint64, stamp time.Time) ([]byte, error) {
	if w.syslogType == "" {
		return logs.AppendNDJSON(w.buffer, w.record(sequence, stamp), w.maxBytes-1)
	}
	w.body = logs.AppendBody(w.body[:0], "syslog", w.baseRecord(sequence, stamp))
	if w.syslogType == "syslog_udp" {
		if len(w.body) > min(w.maxBytes, exporter.SyslogMaxDatagram) {
			return w.buffer, fmt.Errorf("generated syslog message exceeds datagram limit")
		}
		return append(w.buffer, w.body...), nil
	}
	var prefix [24]byte
	frame := strconv.AppendInt(prefix[:0], int64(len(w.body)), 10)
	if len(frame)+1+len(w.body) > w.maxBytes {
		return w.buffer, fmt.Errorf("generated syslog frame exceeds batch limit")
	}
	data := append(w.buffer, frame...)
	data = append(data, ' ')
	return append(data, w.body...), nil
}

func (w *logWorker) record(sequence uint64, stamp time.Time) logs.Record {
	record := w.baseRecord(sequence, stamp)
	if size := w.messageSizer.Size(w.seed, sequence); size > 0 {
		w.body = logs.SizedMessage(w.body[:0], record.Message, size)
		record.Message = string(w.body)
	} else if style := w.styles.Select(w.seed, sequence); style != "json" {
		w.body = logs.AppendBody(w.body[:0], style, record)
		record.Message = string(w.body)
	}
	return record
}

func (w *logWorker) baseRecord(sequence uint64, stamp time.Time) logs.Record {
	return logs.Record{
		Timestamp: stamp, Level: w.severities.Select(w.seed^0x9e3779b97f4a7c15, sequence), Service: w.service,
		Message:  messages[(sequence^w.seed)%uint64(len(messages))],
		Sequence: sequence, HasSequence: true,
	}
}

func (w *logWorker) flush(ctx context.Context, payload []byte, count int) error {
	if count == 0 {
		return nil
	}
	if w.gzipEnabled {
		w.compressed.Reset()
		if w.compressor == nil {
			w.compressor = gzip.NewWriter(&w.compressed)
		} else {
			w.compressor.Reset(&w.compressed)
		}
		_, writeErr := w.compressor.Write(payload)
		if err := errors.Join(writeErr, w.compressor.Close()); err != nil {
			return err
		}
		payload = w.compressed.Bytes()
	}
	start := time.Now()
	var result engine.ExportResult
	var err error
	if w.retry == nil {
		result, err = w.send(ctx, payload, count)
		w.attempts++
	} else {
		out, sendErr := exporter.ExportWithRetry(ctx, *w.retry, func(ctx context.Context) (engine.ExportResult, error) { return w.send(ctx, payload, count) })
		result, err = out.Result, sendErr
		w.attempts += uint64(out.Attempts)
	}
	w.latency.Observe(time.Since(start))
	w.accepted += uint64(result.Accepted)
	w.unknown += uint64(result.Unknown)
	w.bytes += uint64(result.Bytes)
	return err
}
