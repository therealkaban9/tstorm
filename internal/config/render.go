package config

import (
	"maps"
	"net/url"

	"go.yaml.in/yaml/v3"
)

// Render produces effective YAML without resolved tokens or endpoint query values.
func Render(cfg Scenario) ([]byte, error) {
	cfg.Exporters = maps.Clone(cfg.Exporters)
	for name, exporter := range cfg.Exporters {
		if endpoint, err := url.Parse(exporter.Endpoint); err == nil && endpoint.IsAbs() && endpoint.Host != "" {
			endpoint.User = nil
			endpoint.Fragment = ""
			if endpoint.RawQuery != "" {
				endpoint.RawQuery = "redacted"
			}
			exporter.Endpoint = endpoint.String()
		}
		cfg.Exporters[name] = exporter
	}
	return yaml.Marshal(cfg)
}

// Example returns a bounded local configuration for validating and inspecting the CLI.
func Example() Scenario {
	cfg := defaults()
	cfg.APIVersion, cfg.Kind = APIVersion, Kind
	cfg.Metadata.Name = "local-metrics"
	cfg.Profiles = map[string]Profile{"local": {Type: "constant", Rate: 100}}
	cfg.Generators = map[string]Generator{"metrics": {Type: "prometheus", Cardinality: Cardinality{ActiveSeries: 20}}}
	cfg.Exporters = map[string]Exporter{"discard": {Type: "discard"}}
	cfg.Pipelines = []Pipeline{{
		Name: "metrics", Signal: "metrics", Generator: "metrics", Profile: "local", RateUnit: "samples_per_second",
		Batch:     Batch{MaxItems: 100, MaxBytes: "64KiB", FlushInterval: cfg.Scheduler.Resolution},
		Queue:     Queue{Capacity: 1000, MaxBytes: "1MiB", Policy: "drop_newest"},
		Exporters: []string{"discard"},
	}}
	return cfg
}
