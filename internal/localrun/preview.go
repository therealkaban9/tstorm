package localrun

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/telemetry/logs"
	"tstorm/internal/telemetry/metrics"
	"tstorm/internal/telemetry/traces"
)

// BenchmarkScenario prepares an isolated discard workload using the existing
// runnable signal implementations and rate profiles.
func BenchmarkScenario(cfg config.Scenario, signal string) (config.Scenario, error) {
	return discardPipelines(cfg, signal)
}

func discardPipelines(cfg config.Scenario, signal string) (config.Scenario, error) {
	pipelines := make([]config.Pipeline, 0, len(cfg.Pipelines))
	for _, p := range cfg.Pipelines {
		if signal != "" && p.Signal != signal {
			continue
		}
		p.Exporters = []string{"discard"}
		p.Fanout = config.Fanout{}
		pipelines = append(pipelines, p)
	}
	if len(pipelines) == 0 {
		return config.Scenario{}, fmt.Errorf("scenario has no matching pipelines")
	}
	cfg.Pipelines = pipelines
	cfg.Exporters = map[string]config.Exporter{"discard": {Type: "discard"}}
	cfg.Observability.Metrics.Enabled = false
	cfg.Observability.Health.Enabled = false
	cfg.Observability.Pprof.Enabled = false
	cfg.Report.Enabled = false
	cfg.Transport.Retry.Enabled = false
	return cfg, nil
}

// Preview emits deterministic fixture records without starting workers or opening sinks.
func Preview(ctx context.Context, cfg config.Scenario, count int, out io.Writer) error {
	if count <= 0 || len(cfg.Pipelines) != 1 {
		return fmt.Errorf("payload preview requires a positive count and one pipeline")
	}
	signal := cfg.Pipelines[0].Signal
	cfg, err := BenchmarkScenario(cfg, signal)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	start := time.Unix(1, 0).UTC()
	limit, err := config.ByteSize(cfg.Runtime.Limits.MaxPayloadBytes)
	if err != nil {
		return err
	}
	switch signal {
	case "logs":
		plan, err := makePlan(cfg)
		if err != nil {
			return err
		}
		var payload []byte
		worker := logWorker{styles: plan.styles, severities: plan.severities, messageSizer: plan.messageSizer, service: cfg.Metadata.Name, seed: uint64(cfg.Runtime.Seed)}
		for index := range count {
			if err := ctx.Err(); err != nil {
				return err
			}
			payload, err = logs.AppendNDJSON(payload[:0], worker.record(uint64(index), start), plan.maxBatchBytes)
			if err != nil {
				return err
			}
			if int64(len(payload)) > limit {
				return fmt.Errorf("preview record exceeds payload limit")
			}
			if _, err := out.Write(payload); err != nil {
				return err
			}
		}
	case "metrics":
		p := cfg.Pipelines[0]
		plan, err := makeScalarCatalog(cfg, p)
		if err != nil {
			return err
		}
		series := make([]metrics.Series, 0, plan.series)
		for _, family := range plan.families {
			for _, point := range family.Points {
				series = append(series, point.Series)
			}
		}
		catalog, err := metrics.NewCatalog(series, cfg.Runtime.Limits.MaxActiveSeries)
		if err != nil {
			return err
		}
		var labels []metrics.Label
		for index := range count {
			if err := ctx.Err(); err != nil {
				return err
			}
			s, ordinal := catalog.At(uint64(index))
			value := plan.gauge.Value(uint64(index))
			if s.Family().Kind == metrics.CounterKind {
				value = plan.counter.Value(ordinal)
			}
			labels = s.Labels(labels[:0])
			if err := encoder.Encode(struct {
				Name        string          `json:"name"`
				Labels      []metrics.Label `json:"labels"`
				Value       float64         `json:"value"`
				TimestampMS int64           `json:"timestamp_ms"`
			}{s.Family().Name, labels, value, start.UnixMilli()}); err != nil {
				return err
			}
		}
	case "traces":
		plan, err := makeTracePlan(cfg)
		if err != nil {
			return err
		}
		var w traces.Workspace
		var spans []traces.Span
		for index := range count {
			if err := ctx.Err(); err != nil {
				return err
			}
			trace := w.Generate(plan.generator, spans[:0], uint64(index), start)
			spans = trace.Spans
			if err := encoder.Encode(trace); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported signal %q", signal)
	}
	return nil
}
