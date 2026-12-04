package localrun

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tstorm/internal/config"
	"tstorm/internal/telemetry/metrics"
)

func TestScrapeSnapshotsFollowUpdates(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/scrape.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var handler metrics.ScrapeHandler
	for _, tc := range []struct {
		updates uint64
		want    string
	}{
		{0, "synthetic_requests_total{series=\"0\"} 0"},
		{20, "synthetic_requests_total{series=\"0\"} 1"},
		{100, "synthetic_requests_total{series=\"0\"} 5"},
	} {
		if err := plan.publish(&handler, tc.updates); err != nil {
			t.Fatal(err)
		}
		request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		request.Header.Set("Accept", "application/openmetrics-text; version=1.0.0")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), tc.want) ||
			!strings.HasSuffix(response.Body.String(), "# EOF\n") {
			t.Fatalf("updates=%d response=%d %s", tc.updates, response.Code, response.Body)
		}
		for _, name := range []string{"synthetic_request_duration_seconds_count", "synthetic_processing_duration_seconds_count"} {
			want := strings.Replace(tc.want, "synthetic_requests_total", name, 1)
			if !strings.Contains(response.Body.String(), want) {
				t.Fatalf("updates=%d missing %q in %s", tc.updates, want, response.Body)
			}
		}
	}
}

func TestPublishFileSnapshotKeepsLastSnapshotOnOverflow(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/scrape.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "synthetic.om")
	cfg.Exporters["scrape"] = config.Exporter{Type: "file", Path: path, Encoding: "openmetrics_text"}
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &snapshotFile{path: path, format: metrics.OpenMetricsText}
	if err := plan.publish(publisher, 40); err != nil {
		t.Fatal(err)
	}
	prior, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(prior, []byte(`synthetic_requests_total{series="0"} 2`)) || !bytes.HasSuffix(prior, []byte("# EOF\n")) {
		t.Fatalf("snapshot: %v, %q", err, prior)
	}
	plan.limit = 1
	if err := plan.publish(publisher, 80); err == nil {
		t.Fatal("expected snapshot overflow")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(prior, current) {
		t.Fatalf("last snapshot changed: %v", err)
	}
}
