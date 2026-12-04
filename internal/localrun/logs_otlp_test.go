package localrun

import (
	"context"
	"testing"
	"time"

	otlp "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	logdata "go.opentelemetry.io/proto/otlp/logs/v1"

	"tstorm/internal/engine"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/logs"
)

type severitySink struct {
	t *testing.T
}

func (s severitySink) SendLogs(_ context.Context, req *otlp.ExportLogsServiceRequest, count int) (engine.ExportResult, error) {
	s.t.Helper()
	record := req.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	if count != 1 || record.SeverityText != "WARN" || record.SeverityNumber != logdata.SeverityNumber_SEVERITY_NUMBER_WARN {
		s.t.Fatalf("unexpected OTLP record %v", record)
	}
	return engine.ExportResult{Accepted: count}, nil
}

func (severitySink) Close(context.Context) error { return nil }

func TestLogsOTLPSeverity(t *testing.T) {
	levels, err := logs.NewSeverities(map[string]float64{"warn": 1})
	if err != nil {
		t.Fatal(err)
	}
	worker := logWorker{severities: levels, maxBytes: 1024, maxItems: 1}
	err = worker.processOTLP(t.Context(), scheduler.Batch{Count: 1, Timestamp: time.Unix(1, 0)}, severitySink{t})
	if err != nil || worker.accepted != 1 {
		t.Fatalf("accepted=%d, err=%v", worker.accepted, err)
	}
}
