package localrun

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestMixedIndependentPipelines(t *testing.T) {
	cfg := mixedFixture(t)
	got, err := RunScenario(t.Context(), cfg, io.Discard, true)
	if err != nil || len(got) != 3 || got[0].Metrics.Accepted != 4 || got[1].Logs.Accepted != 4 ||
		got[2].Traces.Generated != 4 || got[2].Traces.Accepted != got[2].Traces.Spans {
		t.Fatalf("mixed = %+v, %v", got, err)
	}
}

func TestMixedIsolatesPipelineFailure(t *testing.T) {
	cfg := mixedFixture(t)
	cfg.Pipelines[1].Exporters = []string{"invalid-file"}
	cfg.Exporters["invalid-file"] = config.Exporter{Type: "file", Path: filepath.Join(t.TempDir(), "missing", "logs.ndjson")}
	got, err := RunScenario(t.Context(), cfg, io.Discard, true)
	if err == nil || len(got) != 3 || got[1].Error == "" || got[0].Metrics.Accepted != 4 || got[2].Traces.Generated != 4 {
		t.Fatalf("mixed = %+v, %v", got, err)
	}
}

func mixedFixture(t *testing.T) config.Scenario {
	t.Helper()
	data, err := os.ReadFile("../../configs/examples/mixed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 40 * time.Millisecond
	return cfg
}
