package cli

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"tstorm/internal/webui"
)

func newUICommand() *cobra.Command {
	var options webui.Options
	command := &cobra.Command{
		Use: "ui", Short: "Serve the scenario workbench", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			options.Token = os.Getenv("TSTORM_UI_TOKEN")
			options.Image = os.Getenv("TSTORM_UI_RUNNER_IMAGE")
			options.PrometheusToken = os.Getenv("TSTORM_UI_PROMETHEUS_TOKEN")
			options.AllowedEndpoints = strings.Split(os.Getenv("TSTORM_UI_ALLOWED_ENDPOINTS"), ",")
			options.Logs = cmd.ErrOrStderr()
			if !cmd.Flags().Changed("zones") {
				options.Zones = os.Getenv("TSTORM_UI_ZONES")
			}
			return webui.Serve(cmd.Context(), options)
		},
	}
	command.Flags().StringVar(&options.Listen, "listen", "127.0.0.1:8080", "Workbench listen address")
	command.Flags().StringVar(&options.Scenarios, "scenarios", "", "Directory of mounted YAML scenarios")
	command.Flags().StringVar(&options.Prometheus, "prometheus", "", "Prometheus base URL")
	command.Flags().BoolVar(&options.Kubernetes, "kubernetes", false, "Launch Kubernetes Jobs using the mounted service account")
	command.Flags().BoolVar(&options.Local, "local", false, "Run scenarios inside the workbench process")
	command.Flags().StringVar(&options.Zones, "zones", "", "Comma-separated Kubernetes node zones for zonal Jobs")
	command.Flags().StringVar(&options.NodeWorkload, "node-workload", "", "Kubernetes workload label and NoSchedule taint value for runner nodes")
	return command
}
