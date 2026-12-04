//go:build e2e

package sandboxtest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/exporter"
	"tstorm/internal/localrun"
	"tstorm/internal/telemetry/metrics"
)

func TestVictoriaMetricsStoresRemoteWrite(t *testing.T) {
	address := strings.TrimRight(os.Getenv("TSTORM_VICTORIAMETRICS_URL"), "/")
	if address == "" {
		t.Skip("set TSTORM_VICTORIAMETRICS_URL or run make test-victoriametrics")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 2 * time.Second}
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()

	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/health", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("VictoriaMetrics did not become ready: %v", err)
		case <-poll.C:
		}
	}

	writer, err := exporter.NewRemoteWriteHTTP(exporter.HTTPOptions{
		Endpoint: address + "/api/v1/write", Timeout: 3 * time.Second, DialTimeout: time.Second,
		IdleTimeout: time.Second, MaxInFlight: 1, MaxResponseBytes: 16 << 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close(context.Background()) }()
	runID := strconv.FormatInt(time.Now().UnixNano(), 10)
	labels := []metrics.Label{{Name: "run_id", Value: runID}, {Name: "service", Value: "tstorm"}}
	timestamp := time.Now().Add(-time.Minute).UnixMilli()
	specs := []struct {
		name  string
		kind  metrics.Kind
		value float64
	}{
		{"tstorm_remote_write_counter_total", metrics.CounterKind, 17},
		{"tstorm_remote_write_gauge", metrics.GaugeKind, 42.5},
	}
	var batch []metrics.RemoteSeries
	for _, spec := range specs {
		series, err := metrics.NewSeries(metrics.Family{Name: spec.name, Kind: spec.kind}, labels)
		if err != nil {
			t.Fatal(err)
		}
		prepared, err := metrics.NewRemoteSeries(series, []metrics.RemoteSample{{TimestampMS: timestamp, Value: spec.value}})
		if err != nil {
			t.Fatal(err)
		}
		batch = append(batch, prepared)
	}
	histogram, err := metrics.NewSeries(metrics.Family{Name: "tstorm_remote_write_seconds", Kind: metrics.HistogramKind}, labels)
	if err != nil {
		t.Fatal(err)
	}
	expanded, err := metrics.ExpandRemotePoint(metrics.Point{
		Series: histogram, Timestamp: time.UnixMilli(timestamp), Count: 3, Sum: 3.5,
		Buckets: []metrics.Bucket{{UpperBound: 1, Cumulative: 1}, {UpperBound: math.Inf(1), Cumulative: 3}},
	})
	if err != nil {
		t.Fatal(err)
	}
	batch = append(batch, expanded...)
	encoder, err := metrics.NewRemoteWriteEncoder(64 << 10)
	if err != nil {
		t.Fatal(err)
	}
	body, err := encoder.Encode(nil, batch)
	if err != nil {
		t.Fatal(err)
	}
	result, err := writer.Send(ctx, body, len(batch))
	if err != nil || result.Unknown != len(batch) {
		t.Fatalf("Remote Write send result=%+v err=%v", result, err)
	}
	query, err := url.Parse(address + "/api/v1/query")
	if err != nil {
		t.Fatal(err)
	}
	type expected struct {
		expression string
		value      float64
	}
	var queries []expected
	for _, spec := range specs {
		queries = append(queries, expected{fmt.Sprintf(`%s{run_id=%q,service="tstorm"}`, spec.name, runID), spec.value})
	}
	queries = append(queries,
		expected{fmt.Sprintf(`tstorm_remote_write_seconds_bucket{run_id=%q,le="+Inf"}`, runID), 3},
		expected{fmt.Sprintf(`tstorm_remote_write_seconds_sum{run_id=%q}`, runID), 3.5},
		expected{fmt.Sprintf(`tstorm_remote_write_seconds_count{run_id=%q}`, runID), 3},
	)
	for _, spec := range queries {
		expression := spec.expression
		for {
			value, err := queryValue(ctx, client, *query, expression)
			if err == nil && value == spec.value {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatalf("stored %s=%v, want %v; error=%v", expression, value, spec.value, err)
			case <-poll.C:
			}
		}
	}
}

func TestVictoriaMetricsStoresGeneratedSamples(t *testing.T) {
	address := os.Getenv("TSTORM_VICTORIAMETRICS_URL")
	if address == "" {
		t.Skip("set TSTORM_VICTORIAMETRICS_URL or run make test-victoriametrics")
	}
	file, err := os.Open("../../configs/examples/remote-write.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	cfg, err := config.Load(file, func(string) (string, bool) { return "", false }, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	server := cfg.Exporters["remote"]
	server.Endpoint = strings.TrimRight(address, "/") + "/api/v1/write"
	cfg.Exporters["remote"] = server
	cfg.Runtime.Duration = 300 * time.Millisecond
	generator := cfg.Generators["metrics"]
	generator.Labels = map[string]config.Label{"node": {Cardinality: 5}, "target_zone": {Cardinality: 2}}
	cfg.Generators["metrics"] = generator
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := time.Now().UnixMilli()
	result, err := localrun.RunMetrics(ctx, cfg)
	if err != nil || result.Scheduled != 30 || result.Unknown != 30 || result.Remaining != 0 {
		t.Fatalf("run = %+v, %v", result, err)
	}
	params := url.Values{"match[]": {`synthetic_requests_total{node="4",target_zone="1"}`}, "start": {strconv.FormatInt(start/1000, 10)}}
	client := &http.Client{Timeout: 2 * time.Second}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(address, "/")+"/api/v1/export?"+params.Encode(), nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			closeErr := resp.Body.Close()
			if readErr == nil && closeErr == nil && resp.StatusCode == http.StatusOK && bytes.Contains(data, []byte(`"target_zone":"1"`)) && bytes.Contains(data, []byte(`"node":"4"`)) {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("no generated counter samples were exported by VictoriaMetrics")
		case <-tick.C:
		}
	}
}
