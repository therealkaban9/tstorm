package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/spf13/cobra"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func newRunCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "run", Short: "Run an implemented workload"}
	group.AddCommand(
		newRunCommand(f, "logs", "Run one local JSON logs pipeline", "records/s", localrun.CheckLogs,
			func(cmd *cobra.Command, cfg config.Scenario) (any, error) {
				return localrun.RunLogs(cmd.Context(), cfg, cmd.OutOrStdout())
			}),
		newRunCommand(f, "metrics", "Run one scalar metrics push pipeline", "samples/s", localrun.CheckMetrics,
			func(cmd *cobra.Command, cfg config.Scenario) (any, error) {
				return localrun.RunMetrics(cmd.Context(), cfg)
			}),
		newRunCommand(f, "traces", "Run one synthetic trace pipeline", "traces/s", localrun.CheckTraces,
			func(cmd *cobra.Command, cfg config.Scenario) (any, error) {
				return localrun.RunTraces(cmd.Context(), cfg)
			}),
		newScenarioCommand(f, "scenario", false),
		newScenarioCommand(f, "mixed", true),
	)
	return group
}

func newRunCommand(f *configFlags, signal, description, unit string, check func(config.Scenario) error, run func(*cobra.Command, config.Scenario) (any, error)) *cobra.Command {
	var dryRun bool
	var rate float64
	command := &cobra.Command{
		Use: signal, Short: description, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := f.load(cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("rate") {
				if cfg.Scheduler.Mode == "closed_loop" {
					return fmt.Errorf("--rate requires open_loop mode")
				}
				if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != signal {
					return fmt.Errorf("--rate requires exactly one %s pipeline", signal)
				}
				if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
					return errors.New("--rate must be finite and nonnegative")
				}
				cfg.Profiles[cfg.Pipelines[0].Profile] = config.Profile{Type: "constant", Rate: rate}
			}
			if dryRun {
				if err := check(cfg); err != nil {
					return err
				}
				return renderConfig(cmd, cfg)
			}
			if err := check(cfg); err != nil {
				return err
			}
			result, err := withRunServices(cmd, cfg, run)
			if trace, ok := result.(localrun.TraceResult); ok {
				outcome, level := "completed", "INFO"
				switch {
				case trace.DrainTimedOut:
					outcome, level = "drain_timeout", "ERROR"
				case errors.Is(err, context.Canceled):
					outcome = "interrupted"
				case err != nil:
					outcome, level = "failed", "ERROR"
				}
				result = struct {
					Time     time.Time `json:"time"`
					Level    string    `json:"level"`
					Message  string    `json:"msg"`
					Scenario string    `json:"scenario"`
					Instance string    `json:"instance,omitempty"`
					RunID    string    `json:"run_id,omitempty"`
					Outcome  string    `json:"outcome"`
					localrun.TraceResult
				}{time.Now().UTC(), level, "trace workload summary", cfg.Metadata.Name, cfg.Runtime.TraceNamespace, os.Getenv("TSTORM_TRACE_RUN_ID"), outcome, trace}
			}
			return errors.Join(err, json.NewEncoder(cmd.ErrOrStderr()).Encode(result))
		},
	}
	command.Flags().BoolVar(&dryRun, "dry-run", false, "Validate and render without opening sinks")
	command.Flags().Float64Var(&rate, "rate", 0, "Replace the selected profile with a constant "+unit+" rate")
	return command
}

func newScenarioCommand(f *configFlags, name string, mixed bool) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use: name, Short: "Run independent pipelines from a scenario", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := f.load(cmd)
			if err != nil {
				return err
			}
			if dry {
				if err := localrun.CheckScenario(cfg, mixed); err != nil {
					return err
				}
				return renderConfig(cmd, cfg)
			}
			if err := localrun.CheckScenario(cfg, mixed); err != nil {
				return err
			}
			result, err := withRunServices(cmd, cfg, func(cmd *cobra.Command, cfg config.Scenario) (any, error) {
				return localrun.RunScenario(cmd.Context(), cfg, cmd.OutOrStdout(), mixed)
			})
			return errors.Join(err, json.NewEncoder(cmd.ErrOrStderr()).Encode(result))
		},
	}
	cmd.Flags().BoolVar(&dry, "dry-run", false, "Validate and render without opening sinks")
	return cmd
}
