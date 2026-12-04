//go:build e2e

package sandboxtest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPrometheusStoresBothScrapeFormats(t *testing.T) {
	address := os.Getenv("TSTORM_PROMETHEUS_URL")
	if address == "" {
		t.Skip("set TSTORM_PROMETHEUS_URL or run make test-prometheus")
	}
	endpoint, err := url.Parse(strings.TrimRight(address, "/") + "/api/v1/query")
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		t.Fatal("invalid Prometheus API URL")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	for _, job := range []string{"tstorm-prometheus", "tstorm-openmetrics"} {
		t.Run(job, func(t *testing.T) {
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			for _, metric := range []string{
				"synthetic_requests_total",
				"synthetic_request_duration_seconds_count",
				"synthetic_processing_duration_seconds_count",
			} {
				expression := fmt.Sprintf(`%s{job=%q,series="0"}`, metric, job)
				for {
					value, err := queryValue(ctx, client, *endpoint, expression)
					if err == nil && value > 0 {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatalf("Prometheus did not store %s: value=%v error=%v", expression, value, err)
					case <-tick.C:
					}
				}
			}
		})
	}
}

func queryValue(ctx context.Context, client *http.Client, endpoint url.URL, expression string) (float64, error) {
	query := endpoint.Query()
	query.Set("query", expression)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return 0, err
	}
	response, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("query status: %s", response.Status)
	}
	var document struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []json.RawMessage `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&document); err != nil {
		return 0, err
	}
	if document.Status != "success" || len(document.Data.Result) != 1 || len(document.Data.Result[0].Value) != 2 {
		return 0, fmt.Errorf("query did not return exactly one time series")
	}
	var value string
	if err := json.Unmarshal(document.Data.Result[0].Value[1], &value); err != nil {
		return 0, err
	}
	return strconv.ParseFloat(value, 64)
}
