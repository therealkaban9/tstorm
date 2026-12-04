package cli

import (
	"time"

	"github.com/spf13/cobra"

	"tstorm/internal/localrun"
)

func newServeCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "serve", Short: "Serve synthetic telemetry"}
	var address string
	var refresh time.Duration
	prometheus := &cobra.Command{
		Use: "prometheus", Short: "Publish local synthetic metrics to HTTP or a file", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := f.load(cmd)
			if err != nil {
				return err
			}
			showBanner(cmd, cfg.Observability.Logging.Format)
			return localrun.ServePrometheus(cmd.Context(), cfg, address, refresh)
		},
	}
	prometheus.Flags().StringVar(&address, "listen", "127.0.0.1:9091", "Synthetic scrape listen address")
	prometheus.Flags().DurationVar(&refresh, "refresh", time.Second, "Snapshot update interval")
	group.AddCommand(prometheus, newUICommand())
	return group
}
