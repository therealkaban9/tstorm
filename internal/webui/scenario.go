package webui

import (
	"bytes"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

const maxScenario = 48 << 10

var resourceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func prepareScenario(data []byte, allowed map[string]bool, local bool, zoneCount int) (config.Scenario, []byte, error) {
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		return cfg, nil, err
	}
	if cfg.Runtime.Duration > 30*time.Minute || cfg.Runtime.ShutdownTimeout > 20*time.Second || cfg.Runtime.Workers > 32 ||
		cfg.Runtime.GOMAXPROCS > 2 || cfg.Runtime.TraceReplicas > 5 || len(cfg.Pipelines) > 8 {
		return cfg, nil, fmt.Errorf("scenario exceeds UI runtime limits")
	}
	if cfg.Runtime.TraceReplicas > 1 && (len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "traces") {
		return cfg, nil, fmt.Errorf("multiple replicas require a single trace pipeline")
	}
	if local && cfg.Runtime.TraceReplicas > 1 {
		cfg.Runtime.TraceReplicas = 1
	}
	if zoneCount > 0 {
		if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "traces" {
			return cfg, nil, fmt.Errorf("zonal runs require a single trace pipeline")
		}
		if cfg.Runtime.TraceReplicas > 1 && cfg.Runtime.TraceReplicas != zoneCount {
			return cfg, nil, fmt.Errorf("trace_replicas must match the configured zone count (%d) or be omitted", zoneCount)
		}
		cfg.Runtime.TraceReplicas = zoneCount
		if minimum := cfg.Runtime.TraceChecks.MinGeneratedRate; minimum != nil {
			perZone := *minimum / float64(zoneCount)
			cfg.Runtime.TraceChecks.MinGeneratedRate = &perZone
		}
	}
	for _, pipeline := range cfg.Pipelines {
		if pipeline.Workers != nil && *pipeline.Workers > 32 {
			return cfg, nil, fmt.Errorf("pipeline exceeds 32 workers")
		}
	}
	for _, e := range cfg.Exporters {
		switch e.Type {
		case "discard", "stdout":
			continue
		case "otlp_http", "otlp_grpc", "victoria_logs_jsonline", "prometheus_remote_write":
			endpoint, err := url.Parse(e.Endpoint)
			if !allowed[e.Endpoint] || (err == nil && endpoint.RawQuery != "") || e.Auth != nil || (e.TLS != nil && (e.TLS.InsecureSkipVerify || e.TLS.CAFile != "")) {
				return cfg, nil, fmt.Errorf("exporter requires an approved endpoint without credentials or custom TLS settings")
			}
		default:
			return cfg, nil, fmt.Errorf("unsupported exporter for UI runs")
		}
	}
	if cfg.Report.Output != "" || cfg.Observability.Pprof.Enabled {
		return cfg, nil, fmt.Errorf("UI runs do not support report files or pprof")
	}
	cfg.Observability.Metrics = config.Server{Enabled: !local, Listen: "0.0.0.0:9090", Path: "/metrics"}
	cfg.Observability.Health = config.Server{Enabled: !local}
	cfg.Observability.Logging.Format = "json"
	cfg.Runtime.TraceNamespace = ""
	cfg.Runtime.Limits.MemorySoftLimit = "384MiB"
	if err := localrun.CheckScenario(cfg, false); err != nil {
		return cfg, nil, err
	}
	packed, err := config.Render(cfg)
	if err != nil {
		return cfg, nil, err
	}
	// YAML dollar expansion must not recur when the pod reads the validated config.
	if len(packed) > maxScenario || strings.Contains(string(packed), "${") {
		return cfg, nil, fmt.Errorf("normalized scenario exceeds limits or contains an unresolved environment reference")
	}
	return cfg, packed, nil
}
