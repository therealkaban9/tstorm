package localrun

import (
	"context"
	"fmt"
	"time"

	otlp "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	logdata "go.opentelemetry.io/proto/otlp/logs/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/scheduler"
)

type logsOTLPSink interface {
	SendLogs(context.Context, *otlp.ExportLogsServiceRequest, int) (engine.ExportResult, error)
	Close(context.Context) error
}

func isOTLPLogExporter(name string) bool { return name == "otlp_http" || name == "otlp_grpc" }

func (w *logWorker) processOTLP(ctx context.Context, job scheduler.Batch, sink logsOTLPSink) error {
	scope := &logdata.ScopeLogs{Scope: &common.InstrumentationScope{Name: "tstorm"}}
	req := &otlp.ExportLogsServiceRequest{ResourceLogs: []*logdata.ResourceLogs{{
		Resource:  &resource.Resource{Attributes: []*common.KeyValue{{Key: "service.name", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: w.service}}}}},
		ScopeLogs: []*logdata.ScopeLogs{scope},
	}}}
	// The two nested message length prefixes can grow by at most ten bytes.
	base := proto.Size(req) + 10
	bytes := base
	flush := func() error {
		count := len(scope.LogRecords)
		if count == 0 {
			return nil
		}
		now := time.Now()
		policy := exporter.RetryPolicy{MaxAttempts: 1}
		if w.retry != nil {
			policy = *w.retry
		}
		report, err := exporter.ExportWithRetry(ctx, policy, func(ctx context.Context) (engine.ExportResult, error) { return sink.SendLogs(ctx, req, count) })
		w.latency.Observe(time.Since(now))
		w.attempts += uint64(report.Attempts)
		w.accepted += uint64(report.Result.Accepted)
		w.rejected += uint64(report.Result.Rejected)
		w.unknown += uint64(report.Result.Unknown)
		w.bytes += uint64(report.Result.Bytes)
		clear(scope.LogRecords)
		scope.LogRecords = scope.LogRecords[:0]
		bytes = base
		return err
	}
	for i := range job.Count {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := w.record(job.Sequence+uint64(i), job.Timestamp)
		record := &logdata.LogRecord{TimeUnixNano: uint64(r.Timestamp.UnixNano()), SeverityNumber: logdata.SeverityNumber(logdata.SeverityNumber_value["SEVERITY_NUMBER_"+r.Level]), SeverityText: r.Level,
			Body: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: r.Message}}}
		wireSize := 1 + protowire.SizeBytes(proto.Size(record))
		w.generated++
		if base+wireSize > w.maxBytes {
			w.rejected++
			return fmt.Errorf("generated log exceeds OTLP batch limit")
		}
		if len(scope.LogRecords) == w.maxItems || bytes+wireSize > w.maxBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		scope.LogRecords = append(scope.LogRecords, record)
		bytes += wireSize
	}
	return flush()
}
