//go:build integration

package exporter

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"math/bits"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func httpOptions(endpoint string) HTTPOptions {
	return HTTPOptions{
		Endpoint: endpoint, Timeout: time.Second, DialTimeout: time.Second,
		IdleTimeout: time.Second, MaxInFlight: 8, MaxResponseBytes: 1024,
	}
}

func TestHTTPExporterProtocolsAndReuse(t *testing.T) {
	for _, h2 := range []bool{false, true} {
		name, major := "HTTP1", 1
		if h2 {
			name, major = "HTTP2", 2
		}
		t.Run(name, func(t *testing.T) {
			requests := make(chan struct {
				addr  string
				proto int
			}, 2)
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != "test" || r.Header.Get("Content-Type") != "application/protobuf" {
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				requests <- struct {
					addr  string
					proto int
				}{r.RemoteAddr, r.ProtoMajor}
				_, _ = w.Write([]byte("ok"))
			}))
			server.EnableHTTP2 = h2
			server.StartTLS()
			defer server.Close()
			opts := httpOptions(server.URL)
			opts.HTTP2 = h2
			opts.TLSConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
			opts.Header = http.Header{"Content-Type": {"application/protobuf"}}
			h, err := NewHTTP(opts)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Close(context.Background()) })
			for range 2 {
				result, err := h.Send(t.Context(), []byte("test"), 3)
				if result.Accepted != 0 || result.Unknown != 3 || result.Bytes != 4 || err != nil {
					t.Fatalf("send result=%+v err=%v", result, err)
				}
			}
			first, second := <-requests, <-requests
			if first.proto != major || second.proto != major || first.addr != second.addr {
				t.Fatalf("expected protocol %d and reused connection, got %+v and %+v", major, first, second)
			}
		})
	}
}

func TestHTTPExporterStatusResponseLimitAndRedirect(t *testing.T) {
	var redirects atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/retry":
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(strings.Repeat("x", 10)))
		case "/redirect":
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		default:
			redirects.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	opts := httpOptions(server.URL + "/retry")
	opts.MaxResponseBytes = 4
	h, err := NewHTTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close(context.Background()) }()
	_, err = h.Send(t.Context(), []byte("test"), 1)
	var status *HTTPStatus
	if !errors.As(err, &status) || status.Code != 429 || status.RetryAfter != "2" || !errors.Is(err, ErrHTTPResponseLimit) {
		t.Fatalf("retry error=%v", err)
	}

	r, err := NewHTTP(httpOptions(server.URL + "/redirect"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(context.Background()) }()
	_, err = r.Send(t.Context(), []byte("test"), 1)
	if !errors.As(err, &status) || status.Code != http.StatusTemporaryRedirect || redirects.Load() != 0 {
		t.Fatalf("redirect err=%v downstream requests=%d", err, redirects.Load())
	}
}

func TestHTTPExporterDeadlineAndConcurrency(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)

	opts := httpOptions(server.URL)
	opts.MaxInFlight = 1
	h, err := NewHTTP(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close(context.Background()) }()
	first := make(chan error, 1)
	go func() {
		_, err := h.Send(t.Context(), []byte("first"), 1)
		first <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("first request did not reach server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if _, err := h.Send(ctx, []byte("second"), 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued request error=%v", err)
	}
	if len(started) != 0 {
		t.Fatal("in-flight limit admitted a second request")
	}
	select {
	case err := <-first:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("first request error=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first request exceeded the client deadline")
	}
}

func BenchmarkHTTPExporter(b *testing.B) {
	for _, tc := range []struct {
		name  string
		h2    bool
		cold  bool
		gzip  bool
		count int
	}{
		{name: "h1/warm/small", count: 1},
		{name: "h1/warm/batch", count: 128},
		{name: "h1/cold/batch", cold: true, count: 128},
		{name: "h2/warm/batch", h2: true, count: 128},
		{name: "h2/warm/gzip_batch", h2: true, gzip: true, count: 128},
	} {
		b.Run(tc.name, func(b *testing.B) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					http.Error(w, "bad body", http.StatusBadRequest)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			server.EnableHTTP2 = tc.h2
			server.StartTLS()
			defer server.Close()
			options := httpOptions(server.URL)
			options.HTTP2, options.DisableReuse = tc.h2, tc.cold
			options.TLSConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
			payload := bytes.Repeat([]byte("{\"message\":\"benchmark fixture\"}\n"), tc.count)
			if tc.gzip {
				var compressed bytes.Buffer
				writer := gzip.NewWriter(&compressed)
				if _, err := writer.Write(payload); err != nil {
					b.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					b.Fatal(err)
				}
				payload = compressed.Bytes()
				options.Header = http.Header{"Content-Encoding": {"gzip"}}
			}
			h, err := NewHTTP(options)
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = h.Close(context.Background()) }()
			if _, err := h.Send(b.Context(), payload, tc.count); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			var latency latencyHistogram
			var mu sync.Mutex
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				var local latencyHistogram
				for pb.Next() {
					start := time.Now()
					if _, err := h.Send(b.Context(), payload, tc.count); err != nil {
						b.Error(err)
						return
					}
					local.observe(time.Since(start))
				}
				mu.Lock()
				latency.merge(local)
				mu.Unlock()
			})
			b.StopTimer()
			b.ReportMetric(float64(b.N*tc.count)/b.Elapsed().Seconds(), "records/s")
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "requests/s")
			b.ReportMetric(float64(latency.quantile(95)), "p95_upper_ns")
			b.ReportMetric(float64(latency.quantile(99)), "p99_upper_ns")
		})
	}
}

// Powers-of-two buckets report a conservative upper bound for latency percentiles.
type latencyHistogram [64]uint64

func (h *latencyHistogram) observe(elapsed time.Duration) {
	h[bits.Len64(uint64(elapsed))]++
}

func (h *latencyHistogram) merge(other latencyHistogram) {
	for i, count := range other {
		h[i] += count
	}
}

func (h latencyHistogram) quantile(percent uint64) uint64 {
	var total uint64
	for _, count := range h {
		total += count
	}
	if total == 0 {
		return 0
	}
	rank := total - (100-percent)*total/100
	var seen uint64
	for i, count := range h {
		seen += count
		if seen >= rank {
			return (uint64(1) << i) - 1
		}
	}
	return 0
}
