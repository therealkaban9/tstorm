package cli

import (
	"bytes"
	"errors"
	"log/slog"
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
