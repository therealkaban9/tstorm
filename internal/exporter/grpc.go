package exporter

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"tstorm/internal/engine"
	"tstorm/internal/observability"
)

var ErrGRPCRequestLimit = errors.New("gRPC request exceeds configured message limit")

// GRPCOptions configures a single long-lived OTLP gRPC channel.
type GRPCOptions struct {
	Endpoint        string
	Timeout         time.Duration
	Keepalive       time.Duration
	MaxInFlight     int
	MaxMessageBytes int
	TLSConfig       *tls.Config
	Insecure        bool
	BearerToken     string
	Gzip            bool
}

// GRPC implements the three OTLP unary exports over one shared channel.
type GRPC struct {
	conn     *grpc.ClientConn
	logs     logs.LogsServiceClient
	metrics  metrics.MetricsServiceClient
	traces   traces.TraceServiceClient
	slots    chan struct{}
	timeout  time.Duration
	maxBytes int
	auth     metadata.MD
}

func NewGRPC(options GRPCOptions) (*GRPC, error) {
	host, port, err := net.SplitHostPort(options.Endpoint)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || host == "" || number == 0 || strings.ContainsAny(host, "/@?# \t\r\n") {
		return nil, errors.New("invalid gRPC export endpoint")
	}
	if options.Timeout <= 0 || options.MaxInFlight <= 0 || options.MaxMessageBytes <= 0 ||
		(options.Keepalive != 0 && options.Keepalive < 10*time.Second) {
		return nil, errors.New("invalid gRPC timeout, concurrency, message limit or keepalive")
	}
	if options.Insecure && (options.TLSConfig != nil || options.BearerToken != "") {
		return nil, errors.New("gRPC credentials and TLS settings require a TLS channel")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if options.TLSConfig != nil {
		tlsConfig = options.TLSConfig.Clone()
	}
	creds := credentials.NewTLS(tlsConfig)
	if options.Insecure {
		creds = insecure.NewCredentials()
	}

	calls := []grpc.CallOption{
		grpc.MaxCallSendMsgSize(options.MaxMessageBytes),
		grpc.MaxCallRecvMsgSize(options.MaxMessageBytes),
	}
	if options.Gzip {
		calls = append(calls, grpc.UseCompressor(gzip.Name))
	}
	dial := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithDefaultCallOptions(calls...),
		grpc.WithDisableServiceConfig(),
		grpc.WithDisableRetry(),
		grpc.WithNoProxy(),
	}
	if options.Keepalive > 0 {
		dial = append(dial, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time: options.Keepalive, Timeout: options.Timeout,
		}))
	}
	conn, err := grpc.NewClient("passthrough:///"+options.Endpoint, dial...)
	if err != nil {
		return nil, fmt.Errorf("create gRPC export channel: %w", err)
	}
	return attachGRPC(conn, options), nil
}

func attachGRPC(conn *grpc.ClientConn, options GRPCOptions) *GRPC {
	h := &GRPC{
		conn: conn, logs: logs.NewLogsServiceClient(conn),
		metrics: metrics.NewMetricsServiceClient(conn), traces: traces.NewTraceServiceClient(conn),
		slots:   make(chan struct{}, options.MaxInFlight),
		timeout: options.Timeout, maxBytes: options.MaxMessageBytes,
	}
	if options.BearerToken != "" {
		h.auth = metadata.Pairs("authorization", "Bearer "+options.BearerToken)
	}
	return h
}

func (h *GRPC) SendLogs(ctx context.Context, req *logs.ExportLogsServiceRequest, records int) (engine.ExportResult, error) {
	return sendGRPC(ctx, h, req, records, h.logs.Export, func(resp *logs.ExportLogsServiceResponse) int64 {
		return resp.GetPartialSuccess().GetRejectedLogRecords()
	})
}

func (h *GRPC) SendMetrics(ctx context.Context, req *metrics.ExportMetricsServiceRequest, points int) (engine.ExportResult, error) {
	return sendGRPC(ctx, h, req, points, h.metrics.Export, func(resp *metrics.ExportMetricsServiceResponse) int64 {
		return resp.GetPartialSuccess().GetRejectedDataPoints()
	})
}

func (h *GRPC) SendTraces(ctx context.Context, req *traces.ExportTraceServiceRequest, spans int) (engine.ExportResult, error) {
	return sendGRPC(ctx, h, req, spans, h.traces.Export, func(resp *traces.ExportTraceServiceResponse) int64 {
		return resp.GetPartialSuccess().GetRejectedSpans()
	})
}

func sendGRPC[Req proto.Message, Resp any](ctx context.Context, h *GRPC, req Req, count int,
	invoke func(context.Context, Req, ...grpc.CallOption) (Resp, error),
	rejected func(Resp) int64,
) (engine.ExportResult, error) {
	if count <= 0 || !req.ProtoReflect().IsValid() {
		return engine.ExportResult{}, errors.New("gRPC export requires a nonempty record count and request")
	}
	size := proto.Size(req)
	if size > h.maxBytes {
		return engine.ExportResult{Rejected: count}, ErrGRPCRequestLimit
	}
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	monitor := observability.TransportFrom(ctx)
	var queued time.Time
	if monitor != nil {
		queued = time.Now()
	}

	select {
	case h.slots <- struct{}{}:
		if monitor != nil {
			monitor.Slot(time.Since(queued), true)
		}
		defer func() { <-h.slots }()
	case <-ctx.Done():
		if monitor != nil {
			monitor.Slot(time.Since(queued), false)
		}
		return engine.ExportResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return engine.ExportResult{}, err
	}
	if h.auth != nil {
		ctx = metadata.NewOutgoingContext(ctx, h.auth)
	}
	var started time.Time
	if monitor != nil {
		started = time.Now()
		monitor.Begin()
	}
	resp, err := invoke(ctx, req)
	if monitor != nil {
		monitor.End(time.Since(started), int(status.Code(err)))
	}
	if err != nil {
		if ctx.Err() != nil {
			return engine.ExportResult{Unknown: count}, ctx.Err()
		}
		// Preserve the status code while keeping the receiver's diagnostic text out of logs.
		return engine.ExportResult{Unknown: count}, status.Error(status.Code(err), "OTLP gRPC export failed")
	}
	return otlpAck(count, rejected(resp), size)
}

func otlpAck(count int, rejected int64, size int) (engine.ExportResult, error) {
	// Bytes reports the uncompressed protobuf size for a completed exchange.
	if rejected < 0 || rejected > int64(count) {
		return engine.ExportResult{Unknown: count, Bytes: int64(size)}, errors.New("invalid OTLP partial success count")
	}
	return engine.ExportResult{Accepted: count - int(rejected), Rejected: int(rejected), Bytes: int64(size)}, nil
}

func (h *GRPC) Close(context.Context) error { return h.conn.Close() }
