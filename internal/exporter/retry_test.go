package exporter

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"tstorm/internal/engine"
)

func TestRetryTransientAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	var waits []time.Duration
	hooks := retryHooks{
		now:  func() time.Time { return now },
		wait: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil },
		rand: func() float64 { return .5 },
	}
	policy := RetryPolicy{MaxAttempts: 3, InitialBackoff: time.Second, MaxBackoff: 5 * time.Second, Jitter: .2, RetryUnknown: true}
	attempts := 0
	report, err := retry(t.Context(), policy, hooks, func(context.Context) (engine.ExportResult, error) {
		attempts++
		switch attempts {
		case 1:
			return engine.ExportResult{Unknown: 2, Bytes: 19}, &HTTPStatus{Code: 429, RetryAfter: now.Add(3 * time.Second).Format(http.TimeFormat)}
		case 2:
			return engine.ExportResult{Unknown: 2}, status.Error(codes.Unavailable, "temporary")
		default:
			return engine.ExportResult{Accepted: 2, Bytes: 19}, nil
		}
	})
	if err != nil || report.Attempts != 3 || report.UncertainAttempts != 2 || report.BytesAcrossTries != 38 ||
		report.Result.Accepted != 2 || !slices.Equal(waits, []time.Duration{3 * time.Second, 1800 * time.Millisecond}) {
		t.Fatalf("report=%+v waits=%v err=%v", report, waits, err)
	}
}

func TestRetryStopsWithoutReplayingAcknowledgedRecords(t *testing.T) {
	tests := []struct {
		name   string
		result engine.ExportResult
		err    error
		allow  bool
	}{
		{"partial", engine.ExportResult{Accepted: 1, Rejected: 1}, status.Error(codes.Unavailable, "partial"), true},
		{"uncertain", engine.ExportResult{Unknown: 2}, &HTTPStatus{Code: 503}, false},
		{"permanent", engine.ExportResult{Unknown: 2}, &HTTPStatus{Code: 401}, true},
		{"retry after exceeds cap", engine.ExportResult{Unknown: 2}, &HTTPStatus{Code: 429, RetryAfter: "30"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := RetryPolicy{MaxAttempts: 3, InitialBackoff: time.Second, MaxBackoff: 2 * time.Second, RetryUnknown: tt.allow}
			hooks := retryHooks{time.Now, func(context.Context, time.Duration) error {
				t.Fatal("terminal error started a retry")
				return nil
			}, func() float64 { return 0 }}
			report, err := retry(t.Context(), policy, hooks, func(context.Context) (engine.ExportResult, error) {
				return tt.result, tt.err
			})
			if !errors.Is(err, tt.err) || report.Attempts != 1 || report.Result != tt.result {
				t.Fatalf("report=%+v err=%v", report, err)
			}
		})
	}
}

func TestRetryHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	report, err := ExportWithRetry(ctx, RetryPolicy{
		MaxAttempts: 2, InitialBackoff: time.Hour, MaxBackoff: time.Hour,
	}, func(context.Context) (engine.ExportResult, error) {
		cancel()
		return engine.ExportResult{}, status.Error(codes.Unavailable, "failure")
	})
	if !errors.Is(err, context.Canceled) || report.Attempts != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}
