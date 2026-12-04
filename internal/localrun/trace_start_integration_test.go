//go:build integration

package localrun

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/observability"
)

func TestTraceClosedLoopCapsConcurrentRequests(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); p < n && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		timer := time.NewTimer(15 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			w.Header().Set("Content-Type", "application/x-protobuf")
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	cfg.Runtime.Duration = 250 * time.Millisecond
	cfg.Runtime.Workers = 3
	cfg.Transport.MaxInFlight = 3
	cfg.Scheduler.Mode = "closed_loop"
	cfg.Pipelines[0].Batch.MaxItems = 1
	cfg.Exporters["discard"] = config.Exporter{Type: "otlp_http", Endpoint: server.URL}
	registry := observability.NewRegistry([]observability.PipelineName{{Name: cfg.Pipelines[0].Name, Signal: "traces", Exporter: "discard", Protocol: "otlp_http"}})
	got, err := RunTraces(registry.Attach(t.Context()), cfg)
	if err != nil || peak.Load() != 3 || got.Generated < 3 || got.Attempts != int(got.Generated) ||
		got.Accepted != got.Spans || got.Missed != 0 || got.DrainTimedOut {
		t.Fatalf("peak=%d result=%+v err=%v", peak.Load(), got, err)
	}
	var exposition bytes.Buffer
	if err := registry.Write(&exposition); err != nil {
		t.Fatal(err)
	}
	labels := `pipeline="traces",signal="traces",exporter="discard",protocol="otlp_http"`
	for _, line := range []string{
		"tstorm_otlp_responses_total{" + labels + `,code="200"} ` + strconv.Itoa(got.Attempts),
		"tstorm_otlp_response_seconds_count{" + labels + "} " + strconv.Itoa(got.Attempts),
		"tstorm_otlp_slot_wait_seconds_count{" + labels + "} " + strconv.Itoa(got.Attempts),
		"tstorm_otlp_in_flight{" + labels + "} 0",
	} {
		if !strings.Contains(exposition.String(), line) {
			t.Fatalf("missing metric %s", line)
		}
	}
}

func TestTraceOTLPRetryMetrics(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	cfg.Runtime.Duration = 100 * time.Millisecond
	cfg.Transport.Retry = config.Retry{Enabled: true, RetryUnknown: true, MaxAttempts: 2, InitialBackoff: time.Millisecond, MaxBackoff: time.Millisecond}
	cfg.Exporters["discard"] = config.Exporter{Type: "otlp_http", Endpoint: server.URL}
	registry := observability.NewRegistry([]observability.PipelineName{{Name: cfg.Pipelines[0].Name, Signal: "traces", Exporter: "storage", Protocol: "otlp_http"}})
	result, err := RunTraces(registry.Attach(t.Context()), cfg)
	if err != nil || result.Attempts < 2 || result.Accepted != result.Spans || result.Unknown != 0 {
		t.Fatalf("run=%+v err=%v", result, err)
	}
	var out bytes.Buffer
	if err := registry.Write(&out); err != nil {
		t.Fatal(err)
	}
	labels := `pipeline="traces",signal="traces",exporter="storage",protocol="otlp_http"`
	for _, line := range []string{
		"tstorm_otlp_retries_total{" + labels + "} 1",
		"tstorm_otlp_errors_total{" + labels + "} 1",
		"tstorm_otlp_responses_total{" + labels + `,code="503"} 1`,
	} {
		if !strings.Contains(out.String(), line) {
			t.Fatalf("missing metric %s", line)
		}
	}
}
