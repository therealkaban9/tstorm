package engine_test

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"tstorm/internal/engine"
	"tstorm/internal/exporter"
	"tstorm/internal/scheduler"
)

type benchmarkClock struct{ now time.Time }

func (c *benchmarkClock) Now() time.Time { return c.now }

func (c *benchmarkClock) WaitUntil(ctx context.Context, at time.Time) error {
	c.now = at
	return ctx.Err()
}

type benchmarkProfile struct{}

func (benchmarkProfile) RateAt(time.Duration) float64 { return 1000 }

func BenchmarkSchedulerFanoutDiscard(b *testing.B) {
	for _, tc := range []struct {
		name    string
		targets int
		workers int
	}{
		{name: "one_sink_one_worker", targets: 1, workers: 1},
		{name: "two_sinks_four_workers", targets: 2, workers: 4},
	} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := b.Context()
			plans := []engine.FanoutTarget{
				{Name: "first", Items: 256, Bytes: 64 << 10, Policy: engine.DropNewest},
				{Name: "second", Items: 256, Bytes: 64 << 10, Policy: engine.DropNewest},
			}[:tc.targets]
			fanout, err := engine.NewFanout[[]byte](128<<10, plans)
			if err != nil {
				b.Fatal(err)
			}
			var delivered atomic.Uint64
			sink := exporter.Discard{}
			handlers := make([]engine.Handler[[]byte], tc.workers)
			for i := range handlers {
				handlers[i] = func(ctx context.Context, payload []byte) error {
					result, err := sink.Send(ctx, payload, len(payload))
					delivered.Add(uint64(result.Accepted))
					return err
				}
			}
			done := make(chan error, tc.targets)
			for _, target := range plans {
				queue, _ := fanout.Queue(target.Name)
				go func() { done <- engine.RunWorkers(ctx, queue, handlers) }()
			}
			plannedPayload := bytes.Repeat([]byte{1}, 100)
			var results []engine.Delivery
			settings := scheduler.Settings{Duration: time.Second, Resolution: 100 * time.Millisecond, MaxCatchup: 100}
			submit := func(ctx context.Context, batch scheduler.Batch) (int, error) {
				results = fanout.Publish(ctx, plannedPayload[:batch.Count], int64(batch.Count), results[:0])
				for _, result := range results {
					if result.Admission.Accepted {
						return batch.Count, nil
					}
				}
				return 0, nil
			}
			var clock benchmarkClock
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				clock.now = time.Time{}
				if err := scheduler.Run(ctx, settings, benchmarkProfile{}, &clock, submit, nil); err != nil {
					b.Error(err)
					break
				}
			}
			fanout.Close()
			for range tc.targets {
				if err := <-done; err != nil {
					b.Error(err)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(delivered.Load())/b.Elapsed().Seconds(), "delivered_records/s")
			b.ReportMetric(float64(b.N*1000)/b.Elapsed().Seconds(), "planned_records/s")
			b.ReportMetric(float64(b.N*1000*tc.targets)-float64(delivered.Load()), "missed_copies")
		})
	}
}
