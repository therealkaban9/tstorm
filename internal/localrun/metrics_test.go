package localrun

import (
	"bytes"
	"os"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestRunMetricsDiscard(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/metrics.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 40 * time.Millisecond
	cfg.Profiles["local"] = config.Profile{Type: "constant", Rate: 100}
	result, err := RunMetrics(t.Context(), cfg)
	if err != nil || result.Scheduled != 4 || result.Generated != 4 || result.Accepted != 4 || result.Unknown != 0 || result.Remaining != 0 {
		t.Fatalf("run = %+v, %v", result, err)
	}
}
