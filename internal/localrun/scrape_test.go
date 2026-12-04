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

func TestMetricLabelDomains(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/scrape.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	generator := cfg.Generators["metrics"]
	generator.Cardinality.ActiveSeries = 6
	generator.MetricTypes = map[string]float64{"gauge": 1}
	generator.Labels = map[string]config.Label{"zone": {Cardinality: 2}, "node": {Cardinality: 3}}
	cfg.Generators["metrics"] = generator
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	identities := make(map[string]bool)
	for _, point := range plan.families[0].Points {
		labels := point.Series.Labels(nil)
		if len(labels) != 2 || labels[0].Name != "node" || labels[1].Name != "zone" {
			t.Fatalf("unexpected labels: %v", labels)
		}
		identities[point.Series.Key()] = true
	}
	if len(identities) != 6 {
		t.Fatalf("expected 6 unique series, got %d", len(identities))
	}
	generator.Cardinality.ActiveSeries = 7
	cfg.Generators["metrics"] = generator
	if _, err := makeScrapePlan(cfg); err == nil {
		t.Fatal("configured more series than label domain permits")
	}
}

func TestMetricChurnRotatesBoundedCatalog(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/scrape.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	generator := cfg.Generators["metrics"]
	generator.Cardinality = config.Cardinality{ActiveSeries: 2, ChurnPerSecond: 100}
	generator.MetricTypes = map[string]float64{"counter": 1}
	cfg.Generators["metrics"] = generator
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var handler metrics.ScrapeHandler
	for _, test := range []struct {
		updates, rotations uint64
		want               []string
	}{
		{0, 0, []string{`generation="0",series="0"} 0`, `generation="0",series="1"} 0`}},
		{2, 1, []string{`generation="1",series="0"} 0`, `generation="0",series="1"} 1`}},
		{4, 1, []string{`generation="1",series="0"} 1`, `generation="0",series="1"} 2`}},
		{4, 5, []string{`generation="3",series="0"} 0`, `generation="2",series="1"} 0`}},
	} {
		if err := plan.rotate(test.updates, test.rotations); err != nil {
			t.Fatal(err)
		}
		if err := plan.publish(&handler, test.updates); err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		for _, want := range test.want {
			if !strings.Contains(response.Body.String(), want) {
				t.Fatalf("want %q, got %s", want, response.Body)
			}
		}
		if strings.Count(response.Body.String(), "generation=") != 2 {
			t.Fatalf("retired series survived: %s", response.Body)
		}
	}
}
