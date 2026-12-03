package config

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestLoadPrecedence(t *testing.T) {
	yamlInput := "apiVersion: tstorm/v1\nkind: Scenario\nruntime: {workers: 8, duration: 30s}\nmetadata: {name: 'run-${RUN_ID}'}"
	lookup := mapLookup(map[string]string{"RUN_ID": "sample", "TSTORM_WORKERS": "12"})
	cfg, err := Load(strings.NewReader(yamlInput), lookup, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Workers != 12 || cfg.Runtime.Duration != 30*time.Second ||
		cfg.Runtime.ShutdownTimeout != 10*time.Second || cfg.Metadata.Name != "run-sample" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	workers := 2
	cfg, err = Load(strings.NewReader(yamlInput), lookup, Overrides{Workers: &workers})
	if err != nil || cfg.Runtime.Workers != 2 {
		t.Fatalf("explicit CLI workers = %d, err = %v", cfg.Runtime.Workers, err)
	}
}

func TestLoadStrictYAML(t *testing.T) {
	tests := []struct{ name, input, want string }{
		{"duplicate", "runtime: {workers: 2, workers: 4}", "$.runtime.workers: duplicate field"},
		{"unknown", "runtime: {threads: 2}", "$.runtime.threads: unknown field"},
		{"wrong scalar", "runtime: {workers: 1.5}", "$.runtime.workers: expected int"},
		{"wrong duration", "runtime: {duration: \"soon\"}", "$.runtime.duration: expected"},
		{"null", "runtime: {workers: null}", "$.runtime.workers: null"},
		{"multiple", "kind: Scenario\n---\nkind: Scenario", "exactly one YAML document"},
		{"alias cycle", "profiles: &p {self: *p}", "unknown field"},
		{"merge", "runtime: {<<: {workers: 2}}", "YAML merges are unsupported"},
		{"missing env", "metadata: {name: '${MISSING}'}", "environment variable MISSING is not set"},
		{"malformed env", "metadata: {name: '${MISSING'}", "invalid environment reference"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(strings.NewReader(tt.input), mapLookup(nil), Overrides{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestLoadAliasAndScalarExpansion(t *testing.T) {
	input := "profiles: {one: &base {type: constant, rate: '${SAMPLE_RATE}'}, two: *base}\n"
	cfg, err := Load(strings.NewReader(input), mapLookup(map[string]string{"SAMPLE_RATE": "12.5"}), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profiles["one"].Rate != 12.5 || cfg.Profiles["two"].Rate != 12.5 {
		t.Fatalf("profiles = %+v", cfg.Profiles)
	}
}

func TestLoadSecretRedaction(t *testing.T) {
	const token = "secret-that-must-not-leak"
	input := "exporters: {remote: {type: otlp_http, auth: {token_env: TOKEN}}}"
	cfg, err := Load(strings.NewReader(input), mapLookup(map[string]string{"TOKEN": token}), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	auth := cfg.Exporters["remote"].Auth
	if auth.Token() != token {
		t.Fatal("secret reference did not resolve")
	}
	rendered, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rendered), token) || strings.Contains(fmt.Sprintf("%+v %#v", *auth, *auth), token) {
		t.Fatal("rendered config contains a credential")
	}

	_, err = Load(strings.NewReader(input), mapLookup(nil), Overrides{})
	if err == nil || !strings.Contains(err.Error(), "required secret is missing") {
		t.Fatalf("missing secret error = %v", err)
	}
}

func TestLoadSizeLimit(t *testing.T) {
	_, err := Load(strings.NewReader(strings.Repeat("x", maxConfigBytes+1)), mapLookup(nil), Overrides{})
	if err == nil || !strings.Contains(err.Error(), "config exceeds") {
		t.Fatalf("size limit error = %v", err)
	}
}

func FuzzLoad(f *testing.F) {
	f.Add([]byte("kind: Scenario\nmetadata: {name: '${EXAMPLE}'}"))
	f.Add([]byte("runtime: {workers: 2, workers: 3}"))
	f.Add([]byte("profiles: &p {nested: *p}"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Load(strings.NewReader(string(data)), mapLookup(map[string]string{"EXAMPLE": "ok\nworkers: 8"}), Overrides{})
	})
}

func mapLookup(values map[string]string) LookupEnv {
	return func(key string) (string, bool) { value, ok := values[key]; return value, ok }
}
