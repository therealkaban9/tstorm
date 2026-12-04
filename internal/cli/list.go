package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"tstorm/internal/localrun"
	"tstorm/internal/profile"
	"tstorm/internal/telemetry/logs"
)

func newListCommands() *cobra.Command {
	group := &cobra.Command{Use: "list", Short: "Discover implemented components"}
	group.AddCommand(&cobra.Command{
		Use: "profiles", Short: "List implemented rate profiles", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profiles, err := profile.Builtins()
			if err != nil {
				return err
			}
			for _, name := range profiles.Names() {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), name); err != nil {
					return err
				}
			}
			return nil
		},
	})
	group.AddCommand(&cobra.Command{
		Use: "log-styles", Short: "List implemented log body styles", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, name := range logs.StyleNames() {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), name); err != nil {
					return err
				}
			}
			return nil
		},
	})

	for _, item := range []struct {
		name   string
		values []string
	}{
		{"generators", []string{"logs", "metrics", "traces"}},
		{"exporters", []string{"discard", "file", "otlp_grpc", "otlp_http", "prometheus_remote_write", "scrape", "stdout", "syslog_tcp", "syslog_udp", "victoria_logs_jsonline"}},
		{"encoders", []string{"ndjson", "openmetrics_text", "otlp_protobuf", "prometheus_remote_write", "prometheus_text", "syslog"}},
		{"metric-types", []string{"counter", "gauge", "histogram", "summary"}},
		{"span-providers", localrun.SpanProviders()},
		{"distributions", []string{"uniform"}},
	} {
		group.AddCommand(&cobra.Command{
			Use: item.name, Short: "List supported " + item.name, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				for _, name := range item.values {
					if _, err := fmt.Fprintln(cmd.OutOrStdout(), name); err != nil {
						return err
					}
				}
				return nil
			},
		})
	}

	return group
}
