//go:build e2e

package sandboxtest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func TestTempoStoresGeneratedTraces(t *testing.T) {
	address := strings.TrimRight(os.Getenv("TSTORM_TEMPO_URL"), "/")
	if address == "" {
		t.Skip("set TSTORM_TEMPO_URL or run make test-tempo")
	}
	input, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	fetch, wait := traceReadback(t, ctx, address)
	wait(func() bool { _, status, err := fetch("/ready"); return err == nil && status == http.StatusOK })
	for _, transport := range []struct {
		name, env string
		grpc      bool
	}{
		{"otlp_http", "TSTORM_TEMPO_HTTP", false}, {"otlp_grpc", "TSTORM_TEMPO_GRPC", true},
	} {
		t.Run(transport.name, func(t *testing.T) {
			cfg, err := config.Load(bytes.NewReader(input), func(string) (string, bool) { return "", false }, config.Overrides{})
			if err != nil {
				t.Fatal(err)
			}
			cfg.Runtime.Duration = 300 * time.Millisecond
			generator := cfg.Generators["traces"]
			generator.Events = config.Attributes{MinCount: 1, MaxCount: 2}
			generator.Links = config.TraceLinks{Probability: 1}
			cfg.Generators["traces"] = generator
			cfg.Runtime.Seed = time.Now().UnixNano()
			target := config.Exporter{Type: transport.name, Endpoint: os.Getenv(transport.env)}
			if transport.grpc {
				target.TLS = &config.TLS{Enabled: false}
			}
			cfg.Exporters["discard"] = target
			result, err := localrun.RunTraces(ctx, cfg)
			if err != nil || result.Scheduled != 15 || result.Accepted != result.Spans || result.Rejected != 0 {
				t.Fatalf("trace run=%+v %v", result, err)
			}
			id := fmt.Sprintf("%016x%016x", uint64(cfg.Runtime.Seed), uint64(0))
			wait(func() bool {
				body, status, err := fetch("/api/v2/traces/" + id)
				return err == nil && status == http.StatusOK && bytes.Contains(body, []byte("GET /items")) && bytes.Contains(body, []byte("gateway")) && bytes.Contains(body, []byte("synthetic checkpoint"))
			})
		})
	}
}

func traceReadback(t *testing.T, ctx context.Context, address string) (
	func(string) ([]byte, int, error), func(func() bool),
) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	fetch := func(path string) ([]byte, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+path, nil)
		if err != nil {
			return nil, 0, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		return data, resp.StatusCode, err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	t.Cleanup(ticker.Stop)
	wait := func(check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatalf("trace readiness or query deadline exceeded for %s", address)
			case <-ticker.C:
			}
		}
	}
	return fetch, wait
}
