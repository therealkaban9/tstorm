//go:build e2e

package sandboxtest

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"tstorm/internal/engine"
	"tstorm/internal/exporter"
)

func TestProxyFailureBoundsRetries(t *testing.T) {
	api := strings.TrimRight(os.Getenv("TSTORM_TOXIPROXY_URL"), "/")
	downstream := strings.TrimRight(os.Getenv("TSTORM_TOXIPROXY_LOGS_URL"), "/")
	if api == "" || downstream == "" {
		t.Skip("run make test-faults to configure proxy endpoints")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	client := &http.Client{Timeout: time.Second}
	request := func(ctx context.Context, method, address, body string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, address, strings.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer func() { _ = resp.Body.Close() }() // Response carries only status for this test.
		_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, err
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := request(ctx, http.MethodGet, downstream+"/health", "")
		if err == nil && status == http.StatusOK {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("proxy or receiver unavailable: HTTP %d: %v", status, err)
		case <-ticker.C:
		}
	}
	sink, err := exporter.NewHTTP(exporter.HTTPOptions{
		Endpoint: downstream + "/insert/jsonline",
		Timeout:  200 * time.Millisecond, DialTimeout: 150 * time.Millisecond,
		IdleTimeout: time.Second, MaxInFlight: 1, MaxResponseBytes: 64 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sink.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	for _, scenario := range []struct {
		name, kind, attributes string
		retryUnknown           bool
		attempts               int
	}{
		{"default-latency", "latency", `{"latency":1000}`, false, 1},
		{"bounded-latency", "latency", `{"latency":1000}`, true, 2},
		{"reset", "reset_peer", `{"timeout":0}`, false, 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name := fmt.Sprintf("tstorm-%d", time.Now().UnixNano())
			path := api + "/proxies/victorialogs/toxics"
			body := fmt.Sprintf(`{"name":%q,"type":%q,"stream":"downstream","attributes":%s}`, name, scenario.kind, scenario.attributes)
			if status, err := request(ctx, http.MethodPost, path, body); err != nil || status != http.StatusOK {
				t.Fatalf("create toxic: HTTP %d: %v", status, err)
			}
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if status, err := request(cleanup, http.MethodDelete, path+"/"+name, ""); err != nil || status != http.StatusNoContent {
					t.Errorf("remove toxic: HTTP %d: %v", status, err)
				}
			})
			payload := []byte(fmt.Sprintf("{\"_msg\":%q}\n", name))
			result, err := exporter.ExportWithRetry(ctx, exporter.RetryPolicy{
				MaxAttempts: 2, InitialBackoff: 10 * time.Millisecond, MaxBackoff: 20 * time.Millisecond,
				RetryUnknown: scenario.retryUnknown,
			}, func(ctx context.Context) (engine.ExportResult, error) {
				return sink.Send(ctx, payload, 1)
			})
			if err == nil || result.Attempts != scenario.attempts || result.Result.Unknown != 1 {
				t.Fatalf("fault result=%+v err=%v", result, err)
			}
		})
	}
}
