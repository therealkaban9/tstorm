package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigCommands(t *testing.T) {
	t.Setenv("TSTORM_WORKERS", "5")
	const token = "private-token"
	t.Setenv("TSTORM_TEST_TOKEN", token)
	cfg, err := os.ReadFile("../../configs/examples/metrics.yaml")
	if err != nil {
		t.Fatal(err)
	}
	input := strings.Replace(string(cfg), "discard: {type: discard}",
		"discard: {type: otlp_http, endpoint: 'https://127.0.0.1:1/v1/metrics?key=${TSTORM_TEST_TOKEN}', auth: {token_env: TSTORM_TEST_TOKEN}}", 1)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		args       []string
		exit       int
		wantOut    string
		wantStderr string
	}{
		{name: "init", args: []string{"config", "init"}, wantOut: "name: local-metrics"},
		{name: "schema", args: []string{"config", "schema"}, wantOut: "draft/2020-12/schema"},
		{name: "validate", args: []string{"config", "validate", "--config", path}, wantOut: "valid\n"},
		{name: "render", args: []string{"config", "render", "--config", path, "--workers", "3"}, wantOut: "workers: 3"},
		{name: "inspect scenario", args: []string{"inspect", "scenario", "--config", path}, wantOut: "workers: 5"},
		{name: "inspect cardinality", args: []string{"inspect", "cardinality", "--config", path}, wantOut: "\"active_series\": 20"},
		{name: "invalid workers", args: []string{"config", "validate", "--config", path, "--workers", "0"}, exit: 1, wantStderr: "workers must be positive"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := Run(t.Context(), tt.args, &out, &stderr, BuildInfo{Version: "dev"})
			if code != tt.exit {
				t.Errorf("exit = %d, want %d", code, tt.exit)
			}
			assertOutput(t, "stdout", out.String(), tt.wantOut)
			assertOutput(t, "stderr", stderr.String(), tt.wantStderr)
			if strings.Contains(out.String(), token) || strings.Contains(stderr.String(), token) {
				t.Fatal("command leaked a secret")
			}
		})
	}
}
