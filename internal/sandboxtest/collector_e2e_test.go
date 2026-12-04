//go:build e2e

package sandboxtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func TestCollectorRoutesGeneratedTelemetry(t *testing.T) {
	address := strings.TrimRight(os.Getenv("TSTORM_COLLECTOR_URL"), "/")
	if address == "" {
		t.Skip("set TSTORM_COLLECTOR_URL or run make test-collector")
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	fetch := func(address string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return data, resp.StatusCode, errors.Join(readErr, resp.Body.Close())
	}
	var last string
	wait := func(check func() bool) {
		t.Helper()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatalf("collector route verification timed out: %s", last)
			case <-ticker.C:
			}
		}
	}
	ready := []string{os.Getenv("TSTORM_COLLECTOR_HEALTH"), os.Getenv("TSTORM_VICTORIAMETRICS_URL") + "/health", os.Getenv("TSTORM_VICTORIALOGS_URL") + "/health", os.Getenv("TSTORM_TEMPO_URL") + "/ready"}
	for _, endpoint := range ready {
		wait(func() bool {
			_, status, err := fetch(endpoint)
			last = fmt.Sprintf("GET %s status=%d err=%v", endpoint, status, err)
			return err == nil && status == http.StatusOK
		})
	}
	data, err := os.ReadFile("../../configs/examples/mixed.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 300 * time.Millisecond
	cfg.Runtime.Seed = start.UnixNano()
	cfg.Metadata.Name = "tstorm-collector-" + strconv.FormatInt(cfg.Runtime.Seed, 10)
	for i := range cfg.Pipelines {
		p := &cfg.Pipelines[i]
		p.Exporters = []string{p.Signal}
		cfg.Exporters[p.Signal] = config.Exporter{Type: "otlp_http", Endpoint: address + "/v1/" + p.Signal}
	}
	result, err := localrun.RunScenario(ctx, cfg, io.Discard, true)
	if err != nil || len(result) != 3 || result[0].Metrics.Accepted != 30 || result[1].Logs.Accepted != 30 ||
		result[2].Traces.Spans == 0 || result[2].Traces.Accepted != result[2].Traces.Spans {
		t.Fatalf("collector submission = %+v, %v", result, err)
	}
	params := url.Values{"match[]": {"synthetic_queue_depth"}, "start": {strconv.FormatInt(start.Unix(), 10)}}
	wait(func() bool {
		data, status, err := fetch(os.Getenv("TSTORM_VICTORIAMETRICS_URL") + "/api/v1/export?" + params.Encode())
		last = fmt.Sprintf("metrics export status=%d body=%s err=%v", status, data, err)
		return err == nil && status == http.StatusOK && bytes.Contains(data, []byte("synthetic_queue_depth"))
	})
	query := url.Values{"query": {fmt.Sprintf(`"service.name":%q | limit 20`, cfg.Metadata.Name)}}
	wait(func() bool {
		data, status, err := fetch(os.Getenv("TSTORM_VICTORIALOGS_URL") + "/select/logsql/query?" + query.Encode())
		last = fmt.Sprintf("logs query status=%d body=%s err=%v", status, data, err)
		return err == nil && status == http.StatusOK && bytes.Contains(data, []byte(cfg.Metadata.Name))
	})
	id := fmt.Sprintf("%016x%016x", uint64(cfg.Runtime.Seed), uint64(0))
	wait(func() bool {
		data, status, err := fetch(os.Getenv("TSTORM_TEMPO_URL") + "/api/v2/traces/" + id)
		last = fmt.Sprintf("trace query status=%d body=%s err=%v", status, data, err)
		return err == nil && status == http.StatusOK && bytes.Contains(data, []byte("GET /items"))
	})
	if address := strings.TrimRight(os.Getenv("TSTORM_VICTORIATRACES_URL"), "/"); address != "" {
		wait(func() bool {
			data, status, err := fetch(address + "/select/jaeger/api/traces/" + id)
			last = fmt.Sprintf("VictoriaTraces query status=%d body=%s err=%v", status, data, err)
			return err == nil && status == http.StatusOK && bytes.Contains(data, []byte("GET /items"))
		})
	}
}
