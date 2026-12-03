package cli

import (
	"encoding/json"
	"errors"
	"math"

	"github.com/spf13/cobra"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func newRunCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "run", Short: "Run an implemented workload"}
	var dryRun bool
	var rate float64
	logs := &cobra.Command{
		Use: "logs", Short: "Run one local JSON logs pipeline", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := f.load(cmd)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("rate") {
				if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "logs" {
					return errors.New("--rate requires exactly one logs pipeline")
				}
				if rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
					return errors.New("--rate must be finite and nonnegative")
				}
				cfg.Profiles[cfg.Pipelines[0].Profile] = config.Profile{Type: "constant", Rate: rate}
			}
			if dryRun {
				if err := localrun.CheckLogs(cfg); err != nil {
					return err
				}
				return renderConfig(cmd, cfg)
			}
			result, err := localrun.RunLogs(cmd.Context(), cfg, cmd.OutOrStdout())
			return errors.Join(err, json.NewEncoder(cmd.ErrOrStderr()).Encode(result))
		},
	}
	logs.Flags().BoolVar(&dryRun, "dry-run", false, "Validate and render without opening sinks")
	logs.Flags().Float64Var(&rate, "rate", 0, "Replace the selected profile with a constant records/s rate")
	group.AddCommand(logs)
	return group
}
