//go:build e2e

package sandboxtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func TestVictoriaLogsStoresGeneratedRecords(t *testing.T) {
	address := strings.TrimRight(os.Getenv("TSTORM_VICTORIALOGS_URL"), "/")
	if address == "" {
		t.Skip("set TSTORM_VICTORIALOGS_URL or run make test-victorialogs")
	}
	input, err := os.ReadFile("../../configs/examples/logs-victorialogs.yaml")
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	fetch := func(path string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+path, nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return data, resp.StatusCode, errors.Join(readErr, resp.Body.Close())
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	wait := func(check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal("VictoriaLogs readiness or query deadline exceeded")
			case <-ticker.C:
			}
		}
	}
	wait(func() bool { _, status, err := fetch("/health"); return err == nil && status == http.StatusOK })
	for _, fixture := range []struct{ style, body string }{
		{"json", ""}, {"nginx.access.combined", "GET /items/"}, {"python.traceback", "\nRuntimeError:"}, {"java.stacktrace", "\nCaused by:"},
	} {
		t.Run(fixture.style, func(t *testing.T) {
			cfg, err := config.Load(bytes.NewReader(input), func(string) (string, bool) { return "", false }, config.Overrides{})
			if err != nil {
				t.Fatal(err)
			}
			cfg.Runtime.Duration = 40 * time.Millisecond
			cfg.Metadata.Name = fmt.Sprintf("tstorm-e2e-%d", time.Now().UnixNano())
			target := cfg.Exporters["victorialogs"]
			target.Endpoint = address + "/insert/jsonline"
			cfg.Exporters["victorialogs"] = target
			g := cfg.Generators["logs"]
			g.Styles = []config.Style{{Name: fixture.style, Weight: 1}}
			cfg.Generators["logs"] = g
			result, err := localrun.RunLogs(ctx, cfg, io.Discard)
			if err != nil || result.Scheduled != 4 || result.Unknown != 4 || result.Remaining != 0 {
				t.Fatalf("logs run=%+v %v", result, err)
			}
			query := url.Values{"query": {fmt.Sprintf("service:%q | limit 20", cfg.Metadata.Name)}}
			wait(func() bool {
				body, status, err := fetch("/select/logsql/query?" + query.Encode())
				if err != nil || status != http.StatusOK {
					return false
				}
				decoder := json.NewDecoder(bytes.NewReader(body))
				count := 0
				for decoder.More() {
					var event map[string]string
					if err := decoder.Decode(&event); err != nil || event["service"] != cfg.Metadata.Name ||
						event["_msg"] == "" || !strings.Contains(event["_msg"], fixture.body) {
						return false
					}
					count++
				}
				return count == int(result.Generated)
			})
		})
	}
}
