package metrics

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestScrapeHandler(t *testing.T) {
	family := Family{Name: "test_total", Kind: CounterKind}
	series, err := NewSeries(family, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := []FamilySnapshot{{Family: family, Points: []Point{{Series: series, Value: 7}}}}
	var handler ScrapeHandler
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("uninitialized scrape: %d", res.Code)
	}
	if err := handler.Publish(snapshot); err != nil {
		t.Fatal(err)
	}
	if err := handler.Publish([]FamilySnapshot{{Family: family, Points: []Point{{Series: series, Value: -1}}}}); err == nil {
		t.Fatal("invalid snapshot published")
	}

	tests := []struct {
		method, accept string
		code           int
		typ            string
		eof            bool
	}{
		{http.MethodGet, "", 200, PrometheusContentType, false},
		{http.MethodGet, "application/openmetrics-text; version=1.0.0", 200, OpenMetricsContentType, true},
		{http.MethodGet, "text/plain;q=0,*/*;q=0.5", 200, OpenMetricsContentType, true},
		{http.MethodGet, "text/plain;q=1,application/openmetrics-text;q=0.9", 200, PrometheusContentType, false},
		{http.MethodGet, "application/openmetrics-text; version=8.0.0", 406, "", false},
		{http.MethodHead, "text/plain", 200, PrometheusContentType, false},
		{http.MethodPost, "", 405, "", false},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(tt.method, "/metrics", nil)
		req.Header.Set("Accept", tt.accept)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tt.code {
			t.Errorf("%s %q: status = %d, want %d", tt.method, tt.accept, res.Code, tt.code)
		}
		if tt.typ != "" && res.Header().Get("Content-Type") != tt.typ {
			t.Errorf("%s %q: content type = %q", tt.method, tt.accept, res.Header().Get("Content-Type"))
		}
		if (tt.method == http.MethodHead && res.Body.Len() != 0) || strings.HasSuffix(res.Body.String(), "# EOF\n") != tt.eof {
			t.Errorf("%s %q: unexpected body %s", tt.method, tt.accept, res.Body)
		}
		if tt.method == http.MethodGet && tt.code == http.StatusOK && !strings.Contains(res.Body.String(), "test_total 7\n") {
			t.Errorf("%s %q: valid snapshot was replaced: %s", tt.method, tt.accept, res.Body)
		}
	}
}
