package cli

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/spf13/cobra"

	"tstorm/internal/localrun"
)

func newBenchmarkCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "benchmark", Short: "Measure configured pipelines against discard"}
	for _, name := range []string{"metrics", "logs", "traces", "pipeline"} {
		signal := name
		if name == "pipeline" {
			signal = ""
		}
		group.AddCommand(&cobra.Command{
			Use: name, Short: "Measure generation and pipeline overhead without network output", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg, err := f.load(cmd)
				if err != nil {
					return err
				}
				discard, err := localrun.BenchmarkScenario(cfg, signal)
				if err != nil {
					return err
				}
				result, err := localrun.RunScenario(cmd.Context(), discard, io.Discard, false)
				return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(result))
			},
		})
	}
	return group
}
