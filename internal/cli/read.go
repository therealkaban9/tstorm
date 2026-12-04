package cli

import (
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/spf13/cobra"

	"tstorm/internal/readload"
)

func newReadCommand() *cobra.Command {
	var options readload.Settings
	var tokenEnv string
	cmd := &cobra.Command{
		Use:   "read <prometheus|victoriametrics|victorialogs|tempo|victoriatraces>",
		Short: "Run HTTP queries against a backend at a target requests per second",
		ValidArgs: []string{
			"prometheus", "victoriametrics", "victorialogs", "tempo", "victoriatraces",
		},
		Args: cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			options.Query.Backend = args[0]
			if tokenEnv != "" {
				options.Token = os.Getenv(tokenEnv)
				if options.Token == "" {
					return errors.New("token environment variable is empty or unset")
				}
			}
			report, err := readload.Run(cmd.Context(), options)
			if err != nil && report.ElapsedSeconds == 0 {
				return err
			}
			return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(report))
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&options.Query.URL, "url", "", "Backend base URL including any deployment prefix")
	flags.StringVar(&options.Query.Expression, "query", "", "PromQL, MetricsQL, LogsQL or TraceQL expression")
	flags.StringVar(&options.Query.TraceID, "trace-id", "", "Trace ID to fetch in Tempo or VictoriaTraces")
	flags.DurationVar(&options.Query.Lookback, "lookback", 5*time.Minute, "Rolling search window for logs and traces")
	flags.IntVar(&options.Query.Limit, "limit", 20, "Maximum results per log or trace search")
	flags.IntVar(&options.RPS, "rps", 0, "Target HTTP requests per second")
	flags.DurationVar(&options.Duration, "duration", 30*time.Second, "Scheduling duration")
	flags.IntVar(&options.Workers, "workers", 8, "Maximum concurrent requests")
	flags.DurationVar(&options.Timeout, "timeout", 5*time.Second, "Timeout per request including response read")
	flags.Int64Var(&options.MaxResponseBytes, "max-response-bytes", 16<<20, "Maximum response bytes per request")
	flags.StringVar(&tokenEnv, "token-env", "", "Environment variable holding the bearer token")
	return cmd
}
