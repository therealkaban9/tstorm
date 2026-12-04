package cli

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"tstorm/internal/config"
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
		names = append(names, observability.PipelineName{Name: p.Name, Signal: p.Signal})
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
	if cfg.Observability.Metrics.Enabled {
		cmd.SetContext(registry.Attach(parent))
		defer cmd.SetContext(parent)
	}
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
	logger.Debug("workload started", "pipelines", len(cfg.Pipelines))
	result, err = run(cmd, cfg)
	logger.Debug("workload finished", "failed", err != nil)
	return result, err
}
