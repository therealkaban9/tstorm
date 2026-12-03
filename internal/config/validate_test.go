package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v3"
)

func TestExamplesMatchSchema(t *testing.T) {
	schema, err := Schema()
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile("../../schemas/config.v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(schema, bytes.TrimSpace(saved)) {
		t.Fatal("committed schema differs from config types; run make schema")
	}
	var document any
	if err := json.Unmarshal(schema, &document); err != nil {
		t.Fatal(err)
	}
	compiler := jsonschema.NewCompiler()
	const resource = "https://tstorm.local/config.v1.schema.json"
	if err := compiler.AddResource(resource, document); err != nil {
		t.Fatal(err)
	}
	compiled, err := compiler.Compile(resource)
	if err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob("../../configs/examples/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("config examples: %v, %v", files, err)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var input any
			if err := yaml.Unmarshal(data, &input); err != nil {
				t.Fatal(err)
			}
			if err := compiled.Validate(input); err != nil {
				t.Fatalf("schema: %v", err)
			}
			cfg, err := Load(bytes.NewReader(data), mapLookup(nil), Overrides{})
			if err != nil {
				t.Fatal(err)
			}
			if err := Validate(cfg); err != nil {
				t.Fatalf("semantic validation: %v", err)
			}
		})
	}
}

func TestCanonicalScenario(t *testing.T) {
	data, err := os.ReadFile("../../tstorm-agent-plan.md")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(string(data), "## 13. Canonical YAML configuration")
	if !ok {
		t.Fatal("canonical section missing")
	}
	_, tail, ok = strings.Cut(tail, "```yaml\n")
	if !ok {
		t.Fatal("canonical YAML missing")
	}
	fixture, _, ok := strings.Cut(tail, "\n```")
	if !ok {
		t.Fatal("canonical YAML missing closing fence")
	}
	cfg, err := Load(strings.NewReader(fixture), mapLookup(nil), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestValidateFailures(t *testing.T) {
	tests := []struct {
		name, path string
		mutate     func(*Scenario)
	}{
		{"version", "apiVersion", func(c *Scenario) { c.APIVersion = "tstorm/v2" }},
		{"reference", "pipelines[0].profile", func(c *Scenario) { c.Pipelines[0].Profile = "missing" }},
		{"unit", "pipelines[0].rate_unit", func(c *Scenario) { c.Pipelines[0].RateUnit = "requests_per_second" }},
		{"budget", "pipelines[0].queue", func(c *Scenario) { c.Pipelines[0].Queue.MaxBytes = "128MiB" }},
		{"duplicate pipeline", "pipelines[1].name", func(c *Scenario) { c.Pipelines = append(c.Pipelines, c.Pipelines[0]) }},
		{"cycle", "cyclic profile", func(c *Scenario) {
			c.Profiles["local"] = Profile{Type: "composite", Stages: []Stage{{Duration: 1, Profile: "local"}}}
		}},
		{"incompatible exporter", "pipelines[0].exporters[0]", func(c *Scenario) {
			c.Exporters["discard"] = Exporter{Type: "victoria_logs_jsonline", Endpoint: "http://localhost:9428/"}
		}},
		{"TLS mismatch", "exporters.discard.tls.enabled", func(c *Scenario) {
			c.Exporters["discard"] = Exporter{Type: "otlp_http", Endpoint: "https://localhost/", TLS: &TLS{}}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := os.ReadFile("../../configs/examples/metrics.yaml")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(bytes.NewReader(data), mapLookup(nil), Overrides{})
			if err != nil {
				t.Fatal(err)
			}
			tt.mutate(&cfg)
			err = Validate(cfg)
			if err == nil || !strings.Contains(err.Error(), tt.path) {
				t.Fatalf("error = %v, want %q", err, tt.path)
			}
		})
	}
}

func FuzzValidate(f *testing.F) {
	data, err := os.ReadFile("../../configs/examples/metrics.yaml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Fuzz(func(_ *testing.T, data []byte) {
		cfg, err := Load(bytes.NewReader(data), mapLookup(nil), Overrides{})
		if err == nil {
			_ = Validate(cfg)
		}
	})
}
