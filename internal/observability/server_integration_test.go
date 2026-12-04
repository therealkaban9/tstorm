//go:build integration

package observability

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
)

func TestObservabilityHTTP(t *testing.T) {
	r := NewRegistry([]PipelineName{{Name: "log", Signal: "logs"}})
	o, err := Start(t.Context(), config.Observability{
		Metrics: config.Server{Enabled: true, Listen: "127.0.0.1:0"},
		Health:  config.Server{Enabled: true},
	}, r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := o.Close(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	FromContext(r.Attach(t.Context()), "log").Schedule(3, 3, 0, 0, 0, 0, 0)
	client := &http.Client{Timeout: time.Second}
	for _, tc := range []struct {
		path   string
		status int
		body   string
	}{
		{"/healthz", 204, ""}, {"/readyz", 204, ""}, {"/debug/pprof/", 404, ""},
		{"/metrics", 200, `tstorm_scheduled_total{pipeline="log",signal="logs"} 3`},
	} {
		resp, err := client.Get("http://" + o.servers[0].Addr + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		closeErr := resp.Body.Close()
		if err != nil || closeErr != nil || resp.StatusCode != tc.status || !strings.Contains(string(body), tc.body) {
			t.Fatalf("%s status=%d body=%s err=%v close=%v", tc.path, resp.StatusCode, body, err, closeErr)
		}
	}
}
