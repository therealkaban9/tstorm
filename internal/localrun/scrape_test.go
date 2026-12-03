package localrun

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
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
	}
}
