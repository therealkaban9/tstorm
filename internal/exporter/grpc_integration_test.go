//go:build integration

package exporter

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logdata "go.opentelemetry.io/proto/otlp/logs/v1"
	metricdata "go.opentelemetry.io/proto/otlp/metrics/v1"
	tracedata "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

type testLogsServer struct {
	logs.UnimplementedLogsServiceServer
	handler func(context.Context, *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error)
}

func (s testLogsServer) Export(ctx context.Context, req *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
	return s.handler(ctx, req)
}

type testMetricsServer struct {
	metrics.UnimplementedMetricsServiceServer
}

func (testMetricsServer) Export(context.Context, *metrics.ExportMetricsServiceRequest) (*metrics.ExportMetricsServiceResponse, error) {
	return &metrics.ExportMetricsServiceResponse{}, nil
}

type testTracesServer struct {
	traces.UnimplementedTraceServiceServer
}

func (testTracesServer) Export(context.Context, *traces.ExportTraceServiceRequest) (*traces.ExportTraceServiceResponse, error) {
	return &traces.ExportTraceServiceResponse{}, nil
}

type countingListener struct {
	net.Listener
	connections atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.connections.Add(1)
	}
	return conn, err
}

func startGRPCReceiver(tb testing.TB, secure bool, handler testLogsServer) (GRPCOptions, *countingListener) {
	tb.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	counting := &countingListener{Listener: listener}
	options := GRPCOptions{
		Endpoint: listener.Addr().String(), Timeout: 2 * time.Second, MaxInFlight: 8,
		MaxMessageBytes: 1024 * 1024, Insecure: !secure,
	}
	var serverOpts []grpc.ServerOption
	if secure {
		fixture := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		options.TLSConfig = fixture.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		serverOpts = append(serverOpts, grpc.Creds(credentials.NewTLS(&tls.Config{
			MinVersion: tls.VersionTLS12, Certificates: fixture.TLS.Certificates,
		})))
		fixture.Close()
	}
	server := grpc.NewServer(serverOpts...)
	logs.RegisterLogsServiceServer(server, handler)
	metrics.RegisterMetricsServiceServer(server, testMetricsServer{})
	traces.RegisterTraceServiceServer(server, testTracesServer{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(counting)
	}()
	tb.Cleanup(func() { server.Stop(); <-done })
	return options, counting
}

func fixtureLogs(count int, message string) *logs.ExportLogsServiceRequest {
	records := make([]*logdata.LogRecord, 0, count)
	for range count {
		records = append(records, &logdata.LogRecord{
			TimeUnixNano:   1_786_000_000_000_000_000,
			SeverityNumber: logdata.SeverityNumber_SEVERITY_NUMBER_INFO,
			Body:           &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: message}},
		})
	}
	return &logs.ExportLogsServiceRequest{ResourceLogs: []*logdata.ResourceLogs{{
		ScopeLogs: []*logdata.ScopeLogs{{LogRecords: records}},
	}}}
}

func TestGRPCExporterReuseTLSAndPartialSuccess(t *testing.T) {
	opts, listener := startGRPCReceiver(t, true, testLogsServer{
		handler: func(ctx context.Context, req *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
			auth := metadata.ValueFromIncomingContext(ctx, "authorization")
			if len(auth) != 1 || auth[0] != "Bearer sample-private" {
				return nil, status.Error(codes.Unauthenticated, "credential missing")
			}
			if len(req.ResourceLogs[0].ScopeLogs[0].LogRecords) != 3 {
				return nil, status.Error(codes.InvalidArgument, "unexpected batch")
			}
			return &logs.ExportLogsServiceResponse{PartialSuccess: &logs.ExportLogsPartialSuccess{
				RejectedLogRecords: 1,
			}}, nil
		},
	})
	opts.BearerToken, opts.Gzip = "sample-private", true
	h, err := NewGRPC(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close(context.Background()) }()
	req := fixtureLogs(3, "log record")
	for range 2 {
		res, err := h.SendLogs(t.Context(), req, 3)
		if err != nil || res.Accepted != 2 || res.Rejected != 1 || res.Bytes != int64(proto.Size(req)) {
			t.Fatalf("logs result=%+v err=%v", res, err)
		}
	}
	metricReq := &metrics.ExportMetricsServiceRequest{ResourceMetrics: []*metricdata.ResourceMetrics{{
		ScopeMetrics: []*metricdata.ScopeMetrics{{Metrics: []*metricdata.Metric{{
			Name: "test.metric",
			Data: &metricdata.Metric_Gauge{Gauge: &metricdata.Gauge{DataPoints: []*metricdata.NumberDataPoint{{
				TimeUnixNano: 1_786_000_000_000_000_000, Value: &metricdata.NumberDataPoint_AsInt{AsInt: 7},
			}}}},
		}}}},
	}}}
	if res, err := h.SendMetrics(t.Context(), metricReq, 1); err != nil || res.Accepted != 1 {
		t.Fatalf("metrics result=%+v err=%v", res, err)
	}
	traceReq := &traces.ExportTraceServiceRequest{ResourceSpans: []*tracedata.ResourceSpans{{
		ScopeSpans: []*tracedata.ScopeSpans{{Spans: []*tracedata.Span{{
			Name: "test-span", TraceId: []byte("0123456789abcdef"), SpanId: []byte("01234567"),
			StartTimeUnixNano: 1_786_000_000_000_000_000, EndTimeUnixNano: 1_786_000_000_001_000_000,
		}}}},
	}}}
	if res, err := h.SendTraces(t.Context(), traceReq, 1); err != nil || res.Accepted != 1 {
		t.Fatalf("traces result=%+v err=%v", res, err)
	}
	if listener.connections.Load() != 1 {
		t.Fatalf("expected one reused gRPC connection, got %d", listener.connections.Load())
	}
}

func TestGRPCExporterErrors(t *testing.T) {
	opts, _ := startGRPCReceiver(t, false, testLogsServer{
		handler: func(ctx context.Context, req *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
			if req.ResourceLogs[0].ScopeLogs[0].LogRecords[0].Body.GetStringValue() == "deadline" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return nil, status.Error(codes.Unavailable, "private receiver error")
		},
	})
	opts.MaxMessageBytes = 256
	h, err := NewGRPC(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close(context.Background()) }()
	if res, err := h.SendLogs(t.Context(), fixtureLogs(1, strings.Repeat("x", 400)), 1); !errors.Is(err, ErrGRPCRequestLimit) || res.Rejected != 1 {
		t.Fatalf("oversized result=%+v err=%v", res, err)
	}
	if res, err := h.SendLogs(t.Context(), fixtureLogs(1, "unavailable"), 1); status.Code(err) != codes.Unavailable ||
		res.Unknown != 1 || strings.Contains(err.Error(), "private receiver error") {
		t.Fatalf("transient result=%+v err=%v", res, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	if _, err := h.SendLogs(ctx, fixtureLogs(1, "deadline"), 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline err=%v", err)
	}
}

func BenchmarkGRPCExporter(b *testing.B) {
	for _, tc := range []struct {
		name               string
		secure, gzip, cold bool
		count              int
	}{
		{name: "plain/warm/small", count: 1},
		{name: "plain/warm/batch", count: 128},
		{name: "tls/warm/batch", secure: true, count: 128},
		{name: "tls/warm/gzip_batch", secure: true, gzip: true, count: 128},
		{name: "tls/cold/batch", secure: true, cold: true, count: 128},
	} {
		b.Run(tc.name, func(b *testing.B) {
			options, _ := startGRPCReceiver(b, tc.secure, testLogsServer{
				handler: func(context.Context, *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
					return &logs.ExportLogsServiceResponse{}, nil
				},
			})
			options.Gzip = tc.gzip
			h, err := NewGRPC(options)
			if err != nil {
				b.Fatal(err)
			}
			defer func() { _ = h.Close(context.Background()) }()
			req := fixtureLogs(tc.count, "benchmark record")
			if _, err := h.SendLogs(b.Context(), req, tc.count); err != nil {
				b.Fatal(err)
			}
			var latency latencyHistogram
			var mu sync.Mutex
			b.SetBytes(int64(proto.Size(req)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				var local latencyHistogram
				for pb.Next() {
					start := time.Now()
					client := h
					if tc.cold {
						var err error
						client, err = NewGRPC(options)
						if err != nil {
							b.Error(err)
							return
						}
					}
					_, err := client.SendLogs(b.Context(), req, tc.count)
					if tc.cold {
						err = errors.Join(err, client.Close(context.Background()))
					}
					if err != nil {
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

func BenchmarkOTLPProtoMarshal(b *testing.B) {
	req := fixtureLogs(128, "benchmark record")
	buf := make([]byte, 0, proto.Size(req))
	b.SetBytes(int64(cap(buf)))
	b.ReportAllocs()
	for b.Loop() {
		var err error
		buf, err = (proto.MarshalOptions{}).MarshalAppend(buf[:0], req)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGRPCInProcess(b *testing.B) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	logs.RegisterLogsServiceServer(server, testLogsServer{
		handler: func(context.Context, *logs.ExportLogsServiceRequest) (*logs.ExportLogsServiceResponse, error) {
			return &logs.ExportLogsServiceResponse{}, nil
		},
	})
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()

	conn, err := grpc.NewClient("passthrough:///in-memory",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		b.Fatal(err)
	}
	h := attachGRPC(conn, GRPCOptions{Timeout: time.Second, MaxInFlight: 1, MaxMessageBytes: 1 << 20})
	defer func() { _ = h.Close(context.Background()) }()
	req := fixtureLogs(128, "benchmark record")
	if _, err := h.SendLogs(b.Context(), req, 128); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(proto.Size(req)))
	for b.Loop() {
		if _, err := h.SendLogs(b.Context(), req, 128); err != nil {
			b.Fatal(err)
		}
	}
}
