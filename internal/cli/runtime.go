package cli

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
	"tstorm/internal/observability"
)

// withRunServices owns process runtime settings and administrative listeners
// for the duration of a CLI workload.
func withRunServices(cmd *cobra.Command, cfg config.Scenario, run func(*cobra.Command, config.Scenario) (any, error)) (result any, err error) {
	budget, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil {
		return nil, err
	}
	previousLimit := debug.SetMemoryLimit(budget)
	defer debug.SetMemoryLimit(previousLimit)
	if cfg.Runtime.GOMAXPROCS > 0 {
		old := runtime.GOMAXPROCS(cfg.Runtime.GOMAXPROCS)
		defer runtime.GOMAXPROCS(old)
	}
	names := make([]observability.PipelineName, 0, len(cfg.Pipelines))
	for _, p := range cfg.Pipelines {
		name := observability.PipelineName{Name: p.Name, Signal: p.Signal}
		if p.Signal == "traces" && len(p.Exporters) == 1 {
			target := cfg.Exporters[p.Exporters[0]].Type
			if target == "otlp_http" || target == "otlp_grpc" {
				name.Exporter, name.Protocol = p.Exporters[0], target
			}
		}
		names = append(names, name)
	}
	registry := observability.NewRegistry(names)
	parent := cmd.Context()
	servers, err := observability.Start(parent, cfg.Observability, registry)
	if err != nil {
		return nil, err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(parent), cfg.Runtime.ShutdownTimeout)
		defer cancel()
		err = errors.Join(err, servers.Close(shutdown))
	}()
	if cfg.Observability.Metrics.Enabled || cfg.Runtime.TraceProgress > 0 {
		cmd.SetContext(registry.Attach(parent))
		defer cmd.SetContext(parent)
	}
	showBanner(cmd, cfg.Observability.Logging.Format)
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.Observability.Logging.Level)); err != nil {
		return nil, err
	}
	options := &slog.HandlerOptions{Level: level}
	var handler slog.Handler = slog.NewTextHandler(cmd.ErrOrStderr(), options)
	if cfg.Observability.Logging.Format == "json" {
		handler = slog.NewJSONHandler(cmd.ErrOrStderr(), options)
	}
	logger := slog.New(handler)
	if runID := os.Getenv("TSTORM_TRACE_RUN_ID"); runID != "" {
		logger = logger.With("run_id", runID)
	}
	if cfg.Runtime.TraceProgress > 0 {
		cmd.SetContext(localrun.WithTraceLogger(cmd.Context(), logger))
	}
	if len(cfg.Pipelines) == 1 && cfg.Pipelines[0].Signal == "traces" {
		pipeline := cfg.Pipelines[0]
		workers := cfg.Runtime.Workers
		if pipeline.Workers != nil {
			workers = *pipeline.Workers
		}
		logger.Info("trace workload started", "scenario", cfg.Metadata.Name, "instance", cfg.Runtime.TraceNamespace,
			"pipeline", pipeline.Name, "mode", cfg.Scheduler.Mode, "profile", pipeline.Profile, "workers", workers,
			"duration", cfg.Runtime.Duration.String(), "exporter", cfg.Exporters[pipeline.Exporters[0]].Type)
	} else {
		logger.Debug("workload started", "pipelines", len(cfg.Pipelines))
	}
	result, err = run(cmd, cfg)
	logWorkloadResult(cmd.Context(), logger, result, err)
	return result, err
}

// logWorkloadResult emits at most one warning per pipeline and one terminal
// event. Only counters and fixed messages come from the workload.
func logWorkloadResult(ctx context.Context, logger *slog.Logger, result any, err error) {
	switch result := result.(type) {
	case localrun.Result:
		logPipelineOutcomes(ctx, logger, "logs", result.Missed+result.Evicted, result.Rejected, result.Unknown)
	case localrun.MetricsResult:
		logPipelineOutcomes(ctx, logger, "metrics", result.Missed+result.Evicted, result.Rejected, result.Unknown)
	case localrun.TraceResult:
		logPipelineOutcomes(ctx, logger, "traces", result.Missed+result.Evicted, result.Rejected, result.Unknown)
	case []localrun.PipelineResult:
		for _, pipeline := range result {
			switch {
			case pipeline.Logs != nil:
				v := pipeline.Logs
				logPipelineOutcomes(ctx, logger, "logs", v.Missed+v.Evicted, v.Rejected, v.Unknown)
			case pipeline.Metrics != nil:
				v := pipeline.Metrics
				logPipelineOutcomes(ctx, logger, "metrics", v.Missed+v.Evicted, v.Rejected, v.Unknown)
			case pipeline.Traces != nil:
				v := pipeline.Traces
				logPipelineOutcomes(ctx, logger, "traces", v.Missed+v.Evicted, v.Rejected, v.Unknown)
			}
		}
	}
	switch {
	case err == nil:
		logger.DebugContext(ctx, "workload finished")
	case errors.Is(err, context.Canceled):
		logger.DebugContext(ctx, "workload canceled")
	default:
		logger.ErrorContext(ctx, "workload failed")
	}
}

func logPipelineOutcomes(ctx context.Context, logger *slog.Logger, signal string, dropped, rejected, unknown uint64) {
	if dropped > 0 || rejected > 0 || unknown > 0 {
		logger.WarnContext(ctx, "pipeline delivery incomplete", "signal", signal, "dropped", dropped, "rejected", rejected, "unknown", unknown)
	}
}
