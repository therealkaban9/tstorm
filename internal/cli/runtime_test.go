package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tstorm/internal/localrun"
)

func TestRunDiagnostics(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"run", "logs", "--config", "../../configs/examples/logs.yaml", "--duration", "10ms", "--log-level", "debug", "--log-format", "json"}
	if code := Run(t.Context(), args, &stdout, &stderr, BuildInfo{}); code != 0 {
		t.Fatalf("exit %d, stderr %s", code, &stderr)
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), `"msg":"workload started"`) || !strings.Contains(stderr.String(), `"msg":"workload finished"`) {
		t.Fatalf("stdout=%q stderr=%q", &stdout, &stderr)
	}
}

func TestDiagnosticsOmitRawErrors(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	result := localrun.MetricsResult{Missed: 10, Evicted: 1, Rejected: 2, Unknown: 3}
	logWorkloadResult(t.Context(), logger, result, errors.New("backend echoed sensitive payload"))
	for _, want := range []string{`"level":"WARN"`, `"signal":"metrics"`, `"dropped":11`, `"level":"ERROR"`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in %s", want, &out)
		}
	}
	if strings.Contains(out.String(), "sensitive") {
		t.Fatal("logged raw error")
	}
}

func TestTraceJSONStderr(t *testing.T) {
	for _, path := range []string{"../../configs/examples/traces.yaml", "missing_trace_config.yaml"} {
		var stdout, stderr bytes.Buffer
		args := []string{"run", "traces", "--config", path, "--duration", "20ms", "--log-format", "json"}
		code := Run(t.Context(), args, &stdout, &stderr, BuildInfo{})
		expectFailure := strings.HasPrefix(path, "missing")
		if (code != 0) != expectFailure || stdout.Len() != 0 {
			t.Fatalf("path %q exit=%d stderr=%s", path, code, stderr.String())
		}
		var started, summarized bool
		for line := range strings.SplitSeq(strings.TrimSpace(stderr.String()), "\n") {
			var entry map[string]json.RawMessage
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("non-JSON stderr line %q: %v", line, err)
			}
			started = started || string(entry["msg"]) == `"trace workload started"`
			summarized = summarized || (string(entry["msg"]) == `"trace workload summary"` && entry["generated_traces_per_second"] != nil)
		}
		if !expectFailure && (!started || !summarized) {
			t.Fatalf("missing trace lifecycle messages: %s", stderr.String())
		}
	}
}

func TestTraceThresholdControlsExit(t *testing.T) {
	input, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(input), "runtime:\n", "runtime:\n  trace_checks: {min_generated_traces_per_second: 999999}\n", 1)
	s += "\nobservability: {logging: {format: json, level: info}}\n"
	path := filepath.Join(t.TempDir(), "threshold.yaml")
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	args := []string{"run", "traces", "--config", path, "--duration", "80ms"}
	if code := Run(t.Context(), args, &out, &stderr, BuildInfo{}); code != 1 ||
		!strings.Contains(stderr.String(), "below 999999") ||
		!strings.Contains(stderr.String(), `"outcome":"failed"`) {
		t.Fatalf("exit=%d stderr=%s", code, &stderr)
	}
	for line := range strings.SplitSeq(strings.TrimSpace(stderr.String()), "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatalf("configuration requested JSON stderr, got %q", line)
		}
	}
}
