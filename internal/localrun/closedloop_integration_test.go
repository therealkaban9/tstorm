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

func TestClosedLoopRateFollowsReceiverLatency(t *testing.T) {
	data, err := os.ReadFile("../../configs/examples/logs-victorialogs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 350 * time.Millisecond
	cfg.Runtime.Workers = 2
	cfg.Scheduler.Mode = "closed_loop"
	cfg.Pipelines[0].Batch.MaxItems = 1
	run := func(latency time.Duration) Result {
		t.Helper()
		var active, maxActive atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := active.Add(1)
			defer active.Add(-1)
			for peak := maxActive.Load(); n > peak && !maxActive.CompareAndSwap(peak, n); peak = maxActive.Load() {
			}
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				http.Error(w, "read body", http.StatusBadRequest)
				return
			}
			timer := time.NewTimer(latency)
			defer timer.Stop()
			select {
			case <-timer.C:
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		name := cfg.Pipelines[0].Exporters[0]
		target := cfg.Exporters[name]
		target.Endpoint = server.URL
		target.Compression = ""
		cfg.Exporters[name] = target
		report, err := RunLogs(t.Context(), cfg, io.Discard)
		if err != nil || maxActive.Load() > 2 || report.Scheduled != report.Unknown ||
			report.Unknown != report.ExportAttempts || report.Missed != 0 || report.TargetRate != nil {
			t.Fatalf("latency=%s max in flight=%d report=%+v err=%v", latency, maxActive.Load(), report, err)
		}
		return report
	}
	fast := run(3 * time.Millisecond)
	slow := run(45 * time.Millisecond)
	if slow.Generated == 0 || fast.Generated < 2*slow.Generated {
		t.Fatalf("receiver latency did not reduce throughput: fast=%d slow=%d", fast.Generated, slow.Generated)
	}
}
