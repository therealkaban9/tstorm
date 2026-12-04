package webui

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
	"tstorm/internal/observability"
)

const (
	localPod     = "in-process"
	localHistory = 10
	localLogSize = 64 << 10
)

var errLocalBusy = errors.New("an in-process run is already active")

type localRunner struct {
	mu     sync.Mutex
	active chan struct{}
	runs   []*localRun
	logs   io.Writer
}

type localRun struct {
	run
	logs    logTail
	samples map[string][]series
}

func (l *localRunner) launch(ctx context.Context, cfg config.Scenario) (run, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return run{}, err
	}
	if l.active != nil {
		return run{}, errLocalBusy
	}
	entry := &localRun{
		run:     run{Name: "tstorm-local-" + strings.ToLower(rand.Text()[:12]), Scenario: cfg.Metadata.Name, Status: "Running", Created: time.Now().UTC(), Mode: "local"},
		samples: make(map[string][]series),
	}
	l.active = make(chan struct{})
	if len(l.runs) == localHistory {
		copy(l.runs, l.runs[1:])
		l.runs = l.runs[:localHistory-1]
	}
	l.runs = append(l.runs, entry)
	go l.execute(ctx, cfg, entry)
	return entry.run, nil
}

func (l *localRunner) execute(ctx context.Context, cfg config.Scenario, entry *localRun) {
	cfg.Runtime.TraceNamespace = entry.Name
	var level slog.Level
	// Configuration has already validated the log level.
	_ = level.UnmarshalText([]byte(cfg.Observability.Logging.Level))
	var output io.Writer = &entry.logs
	if l.logs != nil {
		output = io.MultiWriter(l.logs, output)
	}
	logger := slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level})).
		With("run_id", entry.Name, "scenario", entry.Scenario)
	names := make([]observability.PipelineName, 0, len(cfg.Pipelines))
	for _, p := range cfg.Pipelines {
		names = append(names, observability.PipelineName{Name: p.Name, Signal: p.Signal})
	}
	registry := observability.NewRegistry(names)
	ctx = localrun.WithTraceLogger(registry.Attach(ctx), logger)
	type outcome struct {
		pipelines []localrun.PipelineResult
		err       error
	}
	done := make(chan outcome, 1)
	before := readLocalSample(registry)
	logger.InfoContext(ctx, "in-process workload started")
	go func() {
		pipelines, err := localrun.RunScenario(ctx, cfg, &entry.logs, false)
		done <- outcome{pipelines, err}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			before = l.sample(entry, before, readLocalSample(registry))
		case result := <-done:
			l.sample(entry, before, readLocalSample(registry))
			state := "Succeeded"
			switch {
			case ctx.Err() != nil:
				state = "Canceled"
			case result.err != nil:
				state = "Failed"
			}
			logger.Log(ctx, levelForState(state), "in-process workload finished", "status", state, "pipelines", result.pipelines)
			l.mu.Lock()
			entry.Status = state
			close(l.active)
			l.active = nil
			l.mu.Unlock()
			return
		}
	}
}

func levelForState(state string) slog.Level {
	if state == "Failed" {
		return slog.LevelError
	}
	return slog.LevelInfo
}

func (l *localRunner) wait(ctx context.Context) error {
	l.mu.Lock()
	active := l.active
	l.mu.Unlock()
	if active == nil {
		return nil
	}
	select {
	case <-active:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *localRunner) list() []run {
	l.mu.Lock()
	defer l.mu.Unlock()
	runs := make([]run, 0, len(l.runs))
	for _, entry := range l.runs {
		runs = append(runs, entry.run)
	}
	return runs
}

func (l *localRunner) find(name string) *localRun {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, entry := range l.runs {
		if entry.Name == name {
			return entry
		}
	}
	return nil
}

func (l *localRunner) metrics(entry *localRun) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return json.Marshal(entry.samples)
}

type localSample struct {
	at          time.Time
	traffic     map[string]observability.Traffic
	cpu, memory float64
}

func readLocalSample(registry *observability.Registry) localSample {
	values := []metrics.Sample{
		{Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"},
		{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"},
	}
	metrics.Read(values)
	return localSample{at: time.Now(), traffic: registry.Traffic(),
		cpu:    values[0].Value.Float64() - values[1].Value.Float64(),
		memory: float64(values[2].Value.Uint64() - values[3].Value.Uint64())}
}

func (l *localRunner) sample(entry *localRun, before, after localSample) localSample {
	elapsed := after.at.Sub(before.at).Seconds()
	if elapsed <= 0 {
		return after
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for signal, now := range after.traffic {
		prev := before.traffic[signal]
		entry.addPoint("scheduled", signal, after.at, float64(now.Scheduled-prev.Scheduled)/elapsed)
		entry.addPoint("generated", signal, after.at, float64(now.Generated-prev.Generated)/elapsed)
		entry.addPoint("dropped", signal, after.at, float64(now.Dropped-prev.Dropped)/elapsed)
	}
	entry.addPoint("cpu", "", after.at, max(0, (after.cpu-before.cpu)/elapsed))
	entry.addPoint("memory", "", after.at, after.memory)
	return after
}

func (r *localRun) addPoint(key, signal string, at time.Time, value float64) {
	rows := r.samples[key]
	for i := range rows {
		if rows[i].Metric["signal"] == signal {
			rows[i].Values = append(rows[i].Values, metricPoint(at, value))
			return
		}
	}
	labels := map[string]string{}
	if signal != "" {
		labels["signal"] = signal
	}
	r.samples[key] = append(rows, series{Metric: labels, Values: [][]json.RawMessage{metricPoint(at, value)}})
}

func metricPoint(at time.Time, value float64) []json.RawMessage {
	return []json.RawMessage{
		strconv.AppendFloat(nil, float64(at.UnixMilli())/1000, 'f', 3, 64),
		strconv.AppendQuote(nil, strconv.FormatFloat(value, 'g', -1, 64)),
	}
}

type logTail struct {
	mu   sync.Mutex
	data []byte
	next int
}

func (t *logTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if n >= localLogSize {
		t.data = append(t.data[:0], p[n-localLogSize:]...)
		t.next = 0
		return n, nil
	}
	if len(t.data) < localLogSize {
		count := min(localLogSize-len(t.data), n)
		t.data = append(t.data, p[:count]...)
		p = p[count:]
	}
	count := copy(t.data[t.next:], p)
	if len(p) > count {
		copy(t.data, p[count:])
	}
	t.next = (t.next + len(p)) % localLogSize
	return n, nil
}

func (t *logTail) read() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := make([]byte, 0, len(t.data))
	data = append(data, t.data[t.next:]...)
	return append(data, t.data[:t.next]...)
}
