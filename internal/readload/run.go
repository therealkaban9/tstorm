// Package readload schedules bounded HTTP query traffic.
package readload

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"tstorm/internal/scheduler"
)

// Settings defines a finite, open-loop read workload.
type Settings struct {
	Query            Query
	RPS              int
	Duration         time.Duration
	Workers          int
	Timeout          time.Duration
	MaxResponseBytes int64
	Token            string
}

// Report accounts for scheduled HTTP queries and their outcomes.
type Report struct {
	TargetRPS         int     `json:"target_rps"`
	Scheduled         uint64  `json:"scheduled"`
	Attempted         uint64  `json:"attempted"`
	Succeeded         uint64  `json:"succeeded"`
	Failed            uint64  `json:"failed"`
	Dropped           uint64  `json:"dropped"`
	ElapsedSeconds    float64 `json:"elapsed_seconds"`
	MeanLatencyMillis float64 `json:"mean_latency_ms"`
}

type constantRate float64

func (r constantRate) RateAt(time.Duration) float64 { return float64(r) }

// Run schedules queries and returns HTTP outcomes without decoding payloads.
func Run(ctx context.Context, settings Settings) (Report, error) {
	return run(ctx, settings, nil)
}

func run(ctx context.Context, settings Settings, transport http.RoundTripper) (Report, error) {
	report := Report{TargetRPS: settings.RPS}
	if settings.RPS < 1 || settings.RPS > int(time.Second) || settings.Duration <= 0 ||
		settings.Workers < 1 || settings.Timeout <= 0 || settings.MaxResponseBytes < 1 {
		return report, errors.New("rps must be between 1 and 1000000000, and duration, workers, timeout and max-response-bytes must be positive")
	}
	query, err := settings.Query.prepare()
	if err != nil {
		return report, err
	}
	if transport == nil {
		httpTransport := http.DefaultTransport.(*http.Transport).Clone()
		httpTransport.MaxIdleConnsPerHost = settings.Workers
		httpTransport.MaxConnsPerHost = settings.Workers
		defer httpTransport.CloseIdleConnections()
		transport = httpTransport
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   settings.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	jobs := make(chan struct{})
	var succeeded, failed atomic.Uint64
	var latency atomic.Int64
	var workers sync.WaitGroup
	for range settings.Workers {
		workers.Go(func() {
			for range jobs {
				begin := time.Now()
				if execute(ctx, client, query, settings, begin) {
					succeeded.Add(1)
				} else {
					failed.Add(1)
				}
				latency.Add(int64(time.Since(begin)))
			}
		})
	}
	err = scheduler.Run(ctx, scheduler.Settings{
		Duration: settings.Duration, Resolution: time.Second / time.Duration(settings.RPS), MaxCatchup: 1,
	}, constantRate(settings.RPS), nil, func(ctx context.Context, _ scheduler.Batch) (int, error) {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case jobs <- struct{}{}:
			return 1, nil
		default:
			return 0, nil
		}
	}, func(tick scheduler.Tick) {
		report.Scheduled += tick.Planned
		report.Dropped += tick.Missed
	})
	close(jobs)
	workers.Wait()
	if err == nil {
		err = ctx.Err()
	}
	report.Succeeded = succeeded.Load()
	report.Failed = failed.Load()
	report.Attempted = report.Succeeded + report.Failed
	report.ElapsedSeconds = time.Since(start).Seconds()
	if report.Attempted > 0 {
		report.MeanLatencyMillis = float64(latency.Load()) / float64(report.Attempted) / float64(time.Millisecond)
	}
	return report, err
}

func execute(ctx context.Context, client *http.Client, query *queryRequest, settings Settings, now time.Time) bool {
	req := query.newRequest(now).WithContext(ctx)
	if settings.Token != "" {
		req.Header.Set("Authorization", "Bearer "+settings.Token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_, readErr := io.CopyN(io.Discard, resp.Body, settings.MaxResponseBytes)
	if readErr == nil {
		// Probe for EOF to distinguish an exact-size response from an oversized one.
		_, readErr = io.CopyN(io.Discard, resp.Body, 1)
	}
	closeErr := resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300 && errors.Is(readErr, io.EOF) && closeErr == nil
}
