package readload

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestQueryURLWithoutPrefix(t *testing.T) {
	query, err := (Query{Backend: "prometheus", URL: "http://example.test", Expression: "up"}).prepare()
	if err != nil {
		t.Fatal(err)
	}
	if got := query.newRequest(time.Now()).URL.RequestURI(); got != "/api/v1/query?query=up" {
		t.Errorf("request URI = %q", got)
	}
}

func TestQueryEndpoints(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	now := time.Unix(1_800_000_000, 0).UTC()
	tests := []struct {
		backend, expression, traceID, path, key, start string
	}{
		{"prometheus", "up", "", "/prefix/api/v1/query", "query", ""},
		{"victoriametrics", "up", "", "/prefix/api/v1/query", "query", ""},
		{"victorialogs", "service:api", "", "/prefix/select/logsql/query", "query", now.Add(-time.Minute).Format(time.RFC3339)},
		{"tempo", "{ status = error }", "", "/prefix/api/search", "q", "1799999940"},
		{"victoriatraces", "{ status = error }", "", "/prefix/select/tempo/api/search", "q", "1799999940"},
		{"tempo", "", id, "/prefix/api/v2/traces/" + id, "", ""},
		{"victoriatraces", "", id, "/prefix/select/jaeger/api/traces/" + id, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.backend+tt.path, func(t *testing.T) {
			query, err := (Query{
				Backend: tt.backend, URL: "http://example.test/prefix/", Expression: tt.expression,
				TraceID: tt.traceID, Lookback: time.Minute, Limit: 7,
			}).prepare()
			if err != nil {
				t.Fatal(err)
			}
			req := query.newRequest(now)
			params := req.URL.Query()
			if req.Method != http.MethodGet || req.URL.Path != tt.path ||
				params.Get(tt.key) != tt.expression || params.Get("start") != tt.start {
				t.Errorf("unexpected request %s %s", req.Method, req.URL)
			}
			if tt.start != "" && (params.Get("end") == "" || params.Get("limit") != "7") {
				t.Errorf("incomplete search parameters: %v", params)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestReadLoad(t *testing.T) {
	for _, tt := range []struct {
		name      string
		delay     time.Duration
		timeout   time.Duration
		status    int
		body      string
		succeeded uint64
		failed    uint64
		dropped   uint64
	}{
		{"5 RPS", 0, time.Second, 200, "1234", 5, 0, 0},
		{"overload", 350 * time.Millisecond, time.Second, 200, "", 3, 0, 2},
		{"HTTP failure", 0, time.Second, 503, "", 0, 5, 0},
		{"response limit", 0, time.Second, 200, "12345", 0, 5, 0},
		{"timeout", time.Second, 100 * time.Millisecond, 200, "", 0, 5, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				settings := Settings{
					Query: Query{Backend: "prometheus", URL: "http://example.test", Expression: "up"},
					RPS:   5, Duration: time.Second, Workers: 1, Timeout: tt.timeout, MaxResponseBytes: 4, Token: "test",
				}
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if got := req.Header.Get("Authorization"); got != "Bearer test" {
						t.Errorf("authorization header = %q", got)
					}
					timer := time.NewTimer(tt.delay)
					defer timer.Stop()
					select {
					case <-req.Context().Done():
						return nil, fmt.Errorf("fake backend: %w", req.Context().Err())
					case <-timer.C:
						return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
					}
				})
				report, err := run(context.Background(), settings, transport)
				if err != nil {
					t.Fatal(err)
				}
				if report.Scheduled != 5 || report.Attempted != tt.succeeded+tt.failed ||
					report.Succeeded != tt.succeeded || report.Failed != tt.failed || report.Dropped != tt.dropped {
					t.Errorf("unexpected report: %+v", report)
				}
			})
		})
	}
}

func TestCancelInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		start := time.Now()
		settings := Settings{
			Query: Query{Backend: "tempo", URL: "http://example.test", Expression: "{}",
				Lookback: time.Minute, Limit: 5},
			RPS: 5, Duration: time.Minute, Workers: 1, Timeout: time.Minute, MaxResponseBytes: 4,
		}
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cancel()
			<-req.Context().Done()
			return nil, fmt.Errorf("fake backend: %w", req.Context().Err())
		})
		report, err := run(ctx, settings, transport)
		if err != context.Canceled || report.Scheduled != 1 || report.Failed != 1 ||
			time.Since(start) != 200*time.Millisecond {
			t.Fatalf("unexpected cancellation result: %+v, %v", report, err)
		}
	})
}

func BenchmarkQueryRequest(b *testing.B) {
	for _, backend := range []string{"prometheus", "victorialogs", "tempo"} {
		b.Run(backend, func(b *testing.B) {
			query, err := (Query{Backend: backend, URL: "http://example.test", Expression: "test",
				Lookback: time.Minute, Limit: 5}).prepare()
			if err != nil {
				b.Fatal(err)
			}
			now := time.Now()
			b.ReportAllocs()
			for b.Loop() {
				query.newRequest(now)
			}
		})
	}
}
