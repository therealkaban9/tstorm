package exporter

import (
	"context"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"tstorm/internal/engine"
)

// RetryPolicy bounds retries for one logical batch. RetryUnknown explicitly
// permits at-least-once delivery when an attempt's acceptance is uncertain.
type RetryPolicy struct {
	MaxAttempts    int
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	Jitter         float64
	RetryUnknown   bool
}

// AttemptReport separates the last attempt's outcomes from retry overhead.
type AttemptReport struct {
	Result            engine.ExportResult
	Attempts          int
	UncertainAttempts int
	BytesAcrossTries  uint64
}

type retryHooks struct {
	now  func() time.Time
	wait func(context.Context, time.Duration) error
	rand func() float64
}

// ExportWithRetry returns partial acknowledgement as received. Whole-batch
// retries occur only for transient failures with no record-level ACK.
func ExportWithRetry(ctx context.Context, policy RetryPolicy,
	send func(context.Context) (engine.ExportResult, error),
) (AttemptReport, error) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	wait := func(ctx context.Context, delay time.Duration) error {
		if timer == nil {
			timer = time.NewTimer(delay)
		} else {
			timer.Reset(delay)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	return retry(ctx, policy, retryHooks{time.Now, wait, rand.Float64}, send)
}

func retry(ctx context.Context, policy RetryPolicy, hooks retryHooks,
	send func(context.Context) (engine.ExportResult, error),
) (AttemptReport, error) {
	var report AttemptReport
	if policy.MaxAttempts <= 0 || policy.Jitter < 0 || policy.Jitter > 1 || math.IsNaN(policy.Jitter) ||
		(policy.MaxAttempts > 1 && (policy.InitialBackoff <= 0 || policy.MaxBackoff < policy.InitialBackoff)) {
		return report, errors.New("invalid retry limits")
	}
	backoff := policy.InitialBackoff
	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		result, err := send(ctx)
		report.Attempts++
		if result.Accepted != 0 || result.Rejected != 0 || result.Unknown != 0 || report.Result.Unknown == 0 {
			report.Result = result
		}
		if result.Bytes > 0 {
			report.BytesAcrossTries += min(math.MaxUint64-report.BytesAcrossTries, uint64(result.Bytes))
		}
		if result.Unknown > 0 {
			report.UncertainAttempts++
		}
		if err == nil || report.Attempts >= policy.MaxAttempts ||
			result.Accepted != 0 || result.Rejected != 0 || (result.Unknown != 0 && !policy.RetryUnknown) || !transient(err) {
			return report, err
		}
		delay := backoff
		if policy.Jitter > 0 {
			reduction := float64(backoff) * policy.Jitter * hooks.rand()
			if reduction >= float64(backoff) {
				delay = 0
			} else {
				delay -= time.Duration(reduction)
			}
		}
		var e *HTTPStatus
		if errors.As(err, &e) {
			if wait := retryAfter(e.RetryAfter, hooks.now()); wait > policy.MaxBackoff {
				return report, err
			} else {
				delay = max(delay, wait)
			}
		}
		if err := hooks.wait(ctx, delay); err != nil {
			return report, err
		}
		backoff += min(backoff, policy.MaxBackoff-backoff)
	}
}

func transient(err error) bool {
	var httpErr *HTTPStatus
	if errors.As(err, &httpErr) {
		switch httpErr.Code {
		case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		default:
			return false
		}
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.ResourceExhausted, codes.DeadlineExceeded:
		return true
	}
	var networkErr net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.ErrUnexpectedEOF) ||
		(errors.As(err, &networkErr) && networkErr.Timeout())
}

func retryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		return time.Duration(min(seconds, uint64(math.MaxInt64)/uint64(time.Second))) * time.Second
	} else if errors.Is(err, strconv.ErrRange) {
		return time.Duration(math.MaxInt64)
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}
