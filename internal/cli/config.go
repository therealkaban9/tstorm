package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

type configFlags struct {
	path               string
	duration           time.Duration
	shutdownTimeout    time.Duration
	seed               int64
	workers            int
	logLevel           string
	logFormat          string
	effectiveLogFormat string
}

func (f *configFlags) bind(flags *pflag.FlagSet) {
	flags.StringVar(&f.path, "config", "", "Scenario YAML path (default: TSTORM_CONFIG or stdin)")
	flags.DurationVar(&f.duration, "duration", 0, "Override scenario duration")
	flags.DurationVar(&f.shutdownTimeout, "shutdown-timeout", 0, "Override graceful shutdown deadline")
	flags.Int64Var(&f.seed, "seed", 0, "Override random seed")
	flags.IntVar(&f.workers, "workers", 0, "Override default worker count")
	flags.StringVar(&f.logLevel, "log-level", "", "Override diagnostic log level")
	flags.StringVar(&f.logFormat, "log-format", "", "Override diagnostic log format")
}

func (f *configFlags) load(cmd *cobra.Command) (config.Scenario, error) {
	flags := cmd.Flags()
	overrides := config.Overrides{
		Duration:        explicit(flags, "duration", &f.duration),
		ShutdownTimeout: explicit(flags, "shutdown-timeout", &f.shutdownTimeout),
		Seed:            explicit(flags, "seed", &f.seed),
		Workers:         explicit(flags, "workers", &f.workers),
		LogLevel:        explicit(flags, "log-level", &f.logLevel),
		LogFormat:       explicit(flags, "log-format", &f.logFormat),
	}
	path := f.path
	if !flags.Changed("config") {
		path = os.Getenv("TSTORM_CONFIG")
	}
	reader := cmd.InOrStdin()
	if path != "" && path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return config.Scenario{}, fmt.Errorf("open config: %w", err)
		}
		defer func() { _ = file.Close() }() // No writes are made to the input file.
		reader = file
	}
	if path == "" && !flags.Changed("config") {
		if encoded := os.Getenv("TSTORM_CONFIG_BASE64"); encoded != "" {
			if len(encoded) > 65536 {
				return config.Scenario{}, fmt.Errorf("encoded scenario exceeds size limit")
			}
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return config.Scenario{}, fmt.Errorf("invalid encoded scenario: %w", err)
			}
			reader = bytes.NewReader(data)
		}
	}

	cfg, err := config.Load(reader, os.LookupEnv, overrides)
	if err != nil {
		return config.Scenario{}, err
	}
	if instance := os.Getenv("TSTORM_TRACE_INSTANCE"); instance != "" {
		cfg.Runtime.TraceNamespace = instance
	}
	f.effectiveLogFormat = cfg.Observability.Logging.Format
	return cfg, config.Validate(cfg)
}

func explicit[T any](flags *pflag.FlagSet, name string, value *T) *T {
	if flags.Changed(name) {
		return value
	}
	return nil
}

func newConfigCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "config", Short: "Create, validate and render scenarios"}
	group.AddCommand(
		&cobra.Command{
			Use: "init", Short: "Write a bounded example scenario to stdout", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return renderConfig(cmd, config.Example()) },
		},
		&cobra.Command{
			Use: "validate", Short: "Check scenario syntax and semantics", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				if _, err := f.load(cmd); err != nil {
					return err
				}
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "valid")
				return err
			},
		},
		&cobra.Command{
			Use: "render", Short: "Write the redacted effective scenario to stdout", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg, err := f.load(cmd)
				if err != nil {
					return err
				}
				return renderConfig(cmd, cfg)
			},
		},
		&cobra.Command{
			Use: "schema", Short: "Write the versioned JSON Schema to stdout", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				data, err := config.Schema()
				if err != nil {
					return err
				}
				_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
				return err
			},
		},
	)
	return group
}

func newInspectCommands(f *configFlags) *cobra.Command {
	group := &cobra.Command{Use: "inspect", Short: "Inspect scenarios locally without sending traffic"}
	group.AddCommand(
		&cobra.Command{
			Use: "scenario", Short: "Inspect the redacted effective scenario", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg, err := f.load(cmd)
				if err != nil {
					return err
				}
				return renderConfig(cmd, cfg)
			},
		},
		&cobra.Command{
			Use: "cardinality", Short: "Inspect configured metrics series budgets", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				cfg, err := f.load(cmd)
				if err != nil {
					return err
				}
				return inspectCardinality(cmd, cfg)
			},
		},
	)
	var count int
	payload := &cobra.Command{
		Use: "payload", Short: "Preview deterministic synthetic records without exporting", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := f.load(cmd)
			if err != nil {
				return err
			}
			return localrun.Preview(cmd.Context(), cfg, count, cmd.OutOrStdout())
		},
	}
	payload.Flags().IntVar(&count, "count", 1, "Number of records to preview")
	group.AddCommand(payload)
	return group
}

func renderConfig(cmd *cobra.Command, cfg config.Scenario) error {
	data, err := config.Render(cfg)
	if err != nil {
		return err
	}
	_, err = cmd.OutOrStdout().Write(data)
	return err
}

func inspectCardinality(cmd *cobra.Command, cfg config.Scenario) error {
	type pipelineBudget struct {
		Pipeline     string         `json:"pipeline"`
		ActiveSeries int            `json:"active_series"`
		Labels       map[string]int `json:"label_cardinalities"`
	}
	result := struct {
		GlobalMax int              `json:"global_max_active_series"`
		Pipelines []pipelineBudget `json:"metrics_pipelines"`
	}{GlobalMax: cfg.Runtime.Limits.MaxActiveSeries}
	for _, pipeline := range cfg.Pipelines {
		if pipeline.Signal != "metrics" {
			continue
		}
		generator := cfg.Generators[pipeline.Generator]
		labels := make(map[string]int, len(generator.Labels))
		for name, label := range generator.Labels {
			labels[name] = label.Cardinality
		}
		result.Pipelines = append(result.Pipelines, pipelineBudget{pipeline.Name, generator.Cardinality.ActiveSeries, labels})
	}
	if len(result.Pipelines) == 0 {
		return errors.New("scenario has no metrics pipelines")
	}
	out := json.NewEncoder(cmd.OutOrStdout())
	out.SetIndent("", "  ")
	return out.Encode(result)
}
