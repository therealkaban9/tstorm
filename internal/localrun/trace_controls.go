package localrun

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/scheduler"
)

type traceLoggerKey struct{}

func WithTraceLogger(ctx context.Context, logger *slog.Logger) context.Context {
	return context.WithValue(ctx, traceLoggerKey{}, logger)
}

type replicaProfile struct {
	scheduler.LoadProfile
	scheduler.Integrator
	replicas float64
}

func (p replicaProfile) RateAt(elapsed time.Duration) float64 {
	return p.LoadProfile.RateAt(elapsed) / p.replicas
}

func (p replicaProfile) RecordsBetween(start, end time.Duration) float64 {
	return p.Integrator.RecordsBetween(start, end) / p.replicas
}

func checkTraceResult(result TraceResult, checks config.TraceChecks) error {
	var failures []error
	if limit := checks.MaxDroppedRatio; limit != nil {
		lost := result.Scheduled - min(result.Scheduled, result.Generated)
		if ratio := float64(lost) / float64(max(1, result.Scheduled)); ratio > *limit {
			failures = append(failures, fmt.Errorf("dropped trace ratio %.4f exceeds %.4f", ratio, *limit))
		}
	}
	if limit := checks.MaxUnconfirmedRatio; limit != nil {
		unconfirmed := result.Spans - min(result.Spans, result.Accepted)
		if ratio := float64(unconfirmed) / float64(max(1, result.Spans)); ratio > *limit {
			failures = append(failures, fmt.Errorf("unconfirmed span ratio %.4f exceeds %.4f", ratio, *limit))
		}
	}
	if minimum := checks.MinGeneratedRate; minimum != nil && result.TraceRate < *minimum {
		failures = append(failures, fmt.Errorf("generated trace rate %.2f below %.2f", result.TraceRate, *minimum))
	}
	return errors.Join(failures...)
}
