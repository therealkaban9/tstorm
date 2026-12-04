package localrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"tstorm/internal/config"
	"tstorm/internal/engine"
)

// PipelineResult records signal-specific units without treating spans as traces.
type PipelineResult struct {
	Name    string         `json:"name"`
	Signal  string         `json:"signal"`
	Metrics *MetricsResult `json:"metrics,omitempty"`
	Logs    *Result        `json:"logs,omitempty"`
	Traces  *TraceResult   `json:"traces,omitempty"`
	Error   string         `json:"error,omitempty"`
}

func scenarioScopes(cfg config.Scenario, mixed bool) ([]config.Scenario, error) {
	if err := config.Validate(cfg); err != nil {
		return nil, err
	}
	scopes := make([]config.Scenario, 0, len(cfg.Pipelines))
	signals := make(map[string]bool)
	var files []string
	if len(cfg.Pipelines) > 1 && cfg.Report.Enabled && cfg.Report.Output != "" {
		return nil, fmt.Errorf("independent pipeline summaries use stderr instead of one shared report file")
	}
	if len(cfg.Pipelines) > 1 && cfg.Scheduler.Mode == "closed_loop" {
		return nil, fmt.Errorf("closed-loop mode requires a standalone logs or traces pipeline")
	}

	for _, p := range cfg.Pipelines {
		if len(cfg.Pipelines) > 1 && p.Queue.Policy == "block" {
			return nil, fmt.Errorf("pipeline %q: shared queue admission requires drop_newest, drop_oldest or fail", p.Name)
		}
		scope := cfg
		scope.Pipelines = []config.Pipeline{p}
		signals[p.Signal] = true
		var check func(config.Scenario) error
		switch p.Signal {
		case "metrics":
			check = CheckMetrics
		case "logs":
			check = CheckLogs
		case "traces":
			check = CheckTraces
		default:
			return nil, fmt.Errorf("pipeline %q has an unsupported signal", p.Name)
		}
		if err := check(scope); err != nil {
			return nil, fmt.Errorf("pipeline %q: %w", p.Name, err)
		}
		for _, name := range p.Exporters {
			e := cfg.Exporters[name]
			if e.Type != "file" {
				continue
			}
			for _, path := range files {
				if sameFile(path, e.Path) {
					return nil, fmt.Errorf("pipeline %q shares an output file", p.Name)
				}
			}
			files = append(files, e.Path)
		}
		scopes = append(scopes, scope)
	}
	if mixed && len(signals) < 2 {
		return nil, fmt.Errorf("run mixed requires at least two distinct signals")
	}
	return scopes, nil
}

// CheckScenario validates every pipeline before any run opens an exporter.
func CheckScenario(cfg config.Scenario, mixed bool) error {
	_, err := scenarioScopes(cfg, mixed)
	return err
}

type synchronizedWriter struct {
	mu     sync.Mutex
	writer io.Writer
}

func (w *synchronizedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writer.Write(data)
}

// RunScenario runs independent pipelines with a common bounded queue budget.
// Pipeline failure is reported without canceling the other signals.
func RunScenario(ctx context.Context, cfg config.Scenario, stdout io.Writer, mixed bool) ([]PipelineResult, error) {
	scopes, err := scenarioScopes(cfg, mixed)
	if err != nil {
		return nil, err
	}
	var budget *engine.QueueBudget
	if len(scopes) > 1 {
		maxBytes, err := config.ByteSize(cfg.Runtime.Limits.MaxQueueBytes)
		if err != nil {
			return nil, err
		}
		budget, err = engine.NewQueueBudget(maxBytes)
		if err != nil {
			return nil, err
		}
	}
	results := make([]PipelineResult, len(scopes))
	failures := make([]error, len(scopes))
	output := &synchronizedWriter{writer: stdout}
	var wg sync.WaitGroup
	for i, scope := range scopes {
		wg.Go(func() {
			p := scope.Pipelines[0]
			result := PipelineResult{Name: p.Name, Signal: p.Signal}
			var err error
			switch p.Signal {
			case "metrics":
				var report MetricsResult
				report, err = runMetrics(ctx, scope, budget)
				result.Metrics = &report
			case "logs":
				var report Result
				report, err = runLogs(ctx, scope, output, budget)
				result.Logs = &report
			case "traces":
				var report TraceResult
				report, err = runTraces(ctx, scope, budget)
				result.Traces = &report
			}
			if err != nil {
				result.Error = err.Error()
				failures[i] = fmt.Errorf("pipeline %q: %w", p.Name, err)
			}
			results[i] = result
		})
	}
	wg.Wait()
	return results, errors.Join(failures...)
}
