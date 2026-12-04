package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
)

const (
	exitOK        = 0
	exitError     = 1
	exitInterrupt = 130
)

// BuildInfo identifies the binary produced by the build pipeline.
type BuildInfo struct {
	Version string
	Commit  string
}

// Run executes the CLI and returns the process exit code.
func Run(ctx context.Context, args []string, out, stderr io.Writer, build BuildInfo) int {
	root := &cobra.Command{
		Use:           "tstorm",
		Short:         "Generate synthetic observability data",
		Version:       build.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.SetArgs(args)
	root.SetOut(out)
	root.SetErr(stderr)
	var options configFlags
	options.bind(root.PersistentFlags())
	root.PersistentFlags().Bool("no-banner", noBannerByDefault(), "Hide startup artwork")
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, arguments []string) {
		if cmd == root {
			format := options.logFormat
			if !root.PersistentFlags().Changed("log-format") {
				format = os.Getenv("TSTORM_LOG_FORMAT")
			}
			showBanner(cmd, format)
		}
		defaultHelp(cmd, arguments)
	})
	root.AddCommand(newConfigCommands(&options), newInspectCommands(&options), newListCommands(), newRunCommands(&options), newServeCommands(&options), newBenchmarkCommands(&options))
	root.AddCommand(newReadCommand())
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version and build metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "tstorm %s (commit %s)\n", build.Version, build.Commit)
			return err
		},
	})

	if err := root.ExecuteContext(ctx); err != nil {
		// The command's failure still determines its exit code if stderr is unavailable.
		format := options.logFormat
		if !root.PersistentFlags().Changed("log-format") {
			format = options.effectiveLogFormat
			if format == "" {
				format = os.Getenv("TSTORM_LOG_FORMAT")
			}
		}
		if format == "json" {
			slog.New(slog.NewJSONHandler(stderr, nil)).Error("command failed", "error", err.Error())
		} else {
			_, _ = fmt.Fprintln(stderr, err)
		}
		if errors.Is(err, context.Canceled) {
			return exitInterrupt
		}
		return exitError
	}
	return exitOK
}
