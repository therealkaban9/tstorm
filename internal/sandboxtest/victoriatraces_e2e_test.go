//go:build e2e

package sandboxtest

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/localrun"
)

func TestVictoriaTracesStoresGeneratedTraces(t *testing.T) {
	address := strings.TrimRight(os.Getenv("TSTORM_VICTORIATRACES_URL"), "/")
	if address == "" {
		t.Skip("set TSTORM_VICTORIATRACES_URL or run make test-victoriatraces")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	fetch, wait := traceReadback(t, ctx, address)
	wait(func() bool {
		_, status, err := fetch("/health")
		return err == nil && status == http.StatusOK
	})
	data, err := os.ReadFile("../../configs/examples/traces.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(bytes.NewReader(data), func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Runtime.Duration = 300 * time.Millisecond
	cfg.Runtime.Seed = time.Now().UnixNano()
	cfg.Exporters["discard"] = config.Exporter{Type: "otlp_http", Endpoint: address + "/insert/opentelemetry/v1/traces"}
	result, err := localrun.RunTraces(ctx, cfg)
	if err != nil || result.Scheduled == 0 || result.Spans == 0 || result.Accepted != result.Spans || result.Rejected != 0 {
		t.Fatalf("trace run=%+v %v", result, err)
	}
	id := fmt.Sprintf("%016x%016x", uint64(cfg.Runtime.Seed), uint64(0))
	wait(func() bool {
		body, status, err := fetch("/select/jaeger/api/traces/" + id)
		return err == nil && status == http.StatusOK && bytes.Contains(body, []byte("GET /items")) && bytes.Contains(body, []byte("gateway"))
	})
}
