package exporter

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	logs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"

	"tstorm/internal/engine"
)

// OTLPHTTP sends protobuf requests to a configured signal endpoint.
type OTLPHTTP struct {
	http       *HTTP
	maxRequest int
}

func NewOTLPHTTP(options HTTPOptions, maxRequest int) (*OTLPHTTP, error) {
	if maxRequest <= 0 {
		return nil, fmt.Errorf("invalid OTLP HTTP request limit")
	}
	headers := options.Header.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	for name := range headers {
		if strings.EqualFold(name, "Content-Type") || strings.EqualFold(name, "Content-Encoding") {
			delete(headers, name)
		}
	}
	headers.Set("Content-Type", "application/x-protobuf")
	options.Header = headers
	transport, err := NewHTTP(options)
	if err != nil {
		return nil, err
	}
	return &OTLPHTTP{transport, maxRequest}, nil
}

func (h *OTLPHTTP) SendLogs(ctx context.Context, req *logs.ExportLogsServiceRequest, count int) (engine.ExportResult, error) {
	resp := &logs.ExportLogsServiceResponse{}
	return h.send(ctx, req, resp, count, func() int64 { return resp.GetPartialSuccess().GetRejectedLogRecords() })
}

func (h *OTLPHTTP) SendMetrics(ctx context.Context, req *metrics.ExportMetricsServiceRequest, count int) (engine.ExportResult, error) {
	resp := &metrics.ExportMetricsServiceResponse{}
	return h.send(ctx, req, resp, count, func() int64 { return resp.GetPartialSuccess().GetRejectedDataPoints() })
}

func (h *OTLPHTTP) SendTraces(ctx context.Context, req *traces.ExportTraceServiceRequest, count int) (engine.ExportResult, error) {
	resp := &traces.ExportTraceServiceResponse{}
	return h.send(ctx, req, resp, count, func() int64 { return resp.GetPartialSuccess().GetRejectedSpans() })
}

func (h *OTLPHTTP) send(ctx context.Context, req, resp proto.Message, count int, rejected func() int64) (engine.ExportResult, error) {
	if count <= 0 || !req.ProtoReflect().IsValid() {
		return engine.ExportResult{}, fmt.Errorf("invalid OTLP HTTP request")
	}
	if proto.Size(req) > h.maxRequest {
		return engine.ExportResult{Rejected: count}, fmt.Errorf("OTLP HTTP request exceeds configured byte limit")
	}
	wire, err := proto.Marshal(req)
	if err != nil {
		return engine.ExportResult{}, fmt.Errorf("encode OTLP request: %w", err)
	}
	return h.http.send(ctx, wire, count, func(reader io.Reader) (int64, error) {
		data, err := io.ReadAll(reader)
		if err != nil {
			return 0, err
		}
		if err := proto.Unmarshal(data, resp); err != nil {
			return 0, fmt.Errorf("invalid OTLP HTTP response")
		}
		return rejected(), nil
	})
}

func (h *OTLPHTTP) Close(ctx context.Context) error { return h.http.Close(ctx) }
