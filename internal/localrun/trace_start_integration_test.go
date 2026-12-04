//go:build integration

package localrun

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"tstorm/internal/config"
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
	got, err := RunTraces(t.Context(), cfg)
	if err != nil || peak.Load() != 3 || got.Generated < 3 || got.Attempts != int(got.Generated) ||
		got.Accepted != got.Spans || got.Missed != 0 || got.DrainTimedOut {
		t.Fatalf("peak=%d result=%+v err=%v", peak.Load(), got, err)
	}
}
