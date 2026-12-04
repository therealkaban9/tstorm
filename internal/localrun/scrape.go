package localrun

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/metrics"
)

type scrapePlan struct {
	families []metrics.FamilySnapshot
	profile  scheduler.Integrator
	counter  metrics.Counter
	gauge    metrics.Gauge
	series   uint64
	limit    int64
}

func makeScrapePlan(cfg config.Scenario) (scrapePlan, error) {
	if err := config.Validate(cfg); err != nil {
		return scrapePlan{}, err
	}
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "metrics" || cfg.Scheduler.Mode != "open_loop" {
		return scrapePlan{}, fmt.Errorf("serve prometheus requires one open_loop metrics pipeline")
	}
	p := cfg.Pipelines[0]
	if len(p.Exporters) != 1 || cfg.Exporters[p.Exporters[0]].Type != "scrape" {
		return scrapePlan{}, fmt.Errorf("serve prometheus requires one scrape exporter")
	}
	if cfg.Observability.Metrics.Enabled || cfg.Observability.Health.Enabled || cfg.Observability.Pprof.Enabled ||
		cfg.Report.Enabled || cfg.Runtime.GOMAXPROCS != 0 {
		return scrapePlan{}, fmt.Errorf("serve prometheus supports the synthetic scrape endpoint only")
	}
	plan, err := makeScalarCatalog(cfg, p)
	if err != nil {
		return scrapePlan{}, err
	}
	profiles, err := config.BuildProfiles(cfg)
	if err != nil {
		return scrapePlan{}, err
	}
	profile, ok := profiles[p.Profile].(scheduler.Integrator)
	if !ok {
		return scrapePlan{}, fmt.Errorf("scrape profile requires interval integration")
	}
	plan.profile = profile
	return plan, nil
}

func makeScalarCatalog(cfg config.Scenario, p config.Pipeline) (scrapePlan, error) {
	g := cfg.Generators[p.Generator]
	if len(g.Presets) != 0 || len(g.Labels) != 0 || g.Cardinality.ChurnPerSecond != 0 || g.ExemplarRatio != 0 {
		return scrapePlan{}, fmt.Errorf("scalar metrics mode supports a fixed scalar series catalog")
	}
	series := g.Cardinality.ActiveSeries
	if series == 0 {
		series = min(20, cfg.Runtime.Limits.MaxActiveSeries)
	}
	mem, err := config.ByteSize(cfg.Runtime.Limits.MemorySoftLimit)
	if err != nil {
		return scrapePlan{}, err
	}
	limit, err := config.ByteSize(cfg.Runtime.Limits.MaxPayloadBytes)
	if err != nil {
		return scrapePlan{}, err
	}
	if int64(series) > mem/512 || int64(series) > limit/64 {
		return scrapePlan{}, fmt.Errorf("scrape catalog exceeds configured memory or payload budget")
	}
	counterWeight, gaugeWeight := 1.0, 1.0
	if len(g.MetricTypes) > 0 {
		counterWeight, gaugeWeight = g.MetricTypes["counter"], g.MetricTypes["gauge"]
		for kind := range g.MetricTypes {
			if kind != "counter" && kind != "gauge" {
				return scrapePlan{}, fmt.Errorf("scalar metrics mode supports counter and gauge series")
			}
		}
	}
	total := counterWeight + gaugeWeight
	if !(counterWeight >= 0 && gaugeWeight >= 0 && total > 0 && !math.IsInf(total, 0)) {
		return scrapePlan{}, fmt.Errorf("invalid scalar metric weights")
	}
	counters := int(math.Round(float64(series) * (counterWeight / total)))

	counter, err := metrics.NewCounter(1, 0)
	if err != nil {
		return scrapePlan{}, err
	}
	gauge, err := metrics.NewGauge(0, 100, uint64(cfg.Runtime.Seed))
	if err != nil {
		return scrapePlan{}, err
	}
	plan := scrapePlan{counter: counter, gauge: gauge, series: uint64(series), limit: limit}
	for _, spec := range []struct {
		family metrics.Family
		count  int
	}{
		{metrics.Family{Name: "synthetic_requests_total", Kind: metrics.CounterKind, Help: "Synthetic requests"}, counters},
		{metrics.Family{Name: "synthetic_queue_depth", Kind: metrics.GaugeKind, Help: "Synthetic queue depth"}, series - counters},
	} {
		if spec.count == 0 {
			continue
		}
		snapshot := metrics.FamilySnapshot{Family: spec.family, Points: make([]metrics.Point, 0, spec.count)}
		for index := range spec.count {
			series, err := metrics.NewSeries(spec.family, []metrics.Label{{Name: "series", Value: strconv.Itoa(index)}})
			if err != nil {
				return scrapePlan{}, err
			}
			snapshot.Points = append(snapshot.Points, metrics.Point{Series: series})
		}
		plan.families = append(plan.families, snapshot)
	}
	return plan, nil
}

func (p scrapePlan) publish(handler *metrics.ScrapeHandler, updates uint64) error {
	var index uint64
	for _, family := range p.families {
		for i := range family.Points {
			ordinal := updates / p.series
			if index < updates%p.series {
				ordinal++
			}
			point := &family.Points[i]
			if family.Family.Kind == metrics.CounterKind {
				point.Value = p.counter.Value(ordinal)
			} else {
				point.Value = p.gauge.Value(index + ordinal*p.series)
			}
			index++
		}
	}
	return handler.PublishBounded(p.families, p.limit)
}

// ServePrometheus runs a pull-only local synthetic feed. Refresh drives the
// snapshot cadence independently of how often clients scrape the endpoint.
func ServePrometheus(ctx context.Context, cfg config.Scenario, address string, refresh time.Duration) error {
	if address == "" || refresh <= 0 {
		return fmt.Errorf("scrape address and positive refresh interval are required")
	}
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		return err
	}
	var handler metrics.ScrapeHandler
	if err := plan.publish(&handler, 0); err != nil {
		return err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return fmt.Errorf("open scrape listener: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/metrics", &handler)
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	start := time.Now()
	ticker := time.NewTicker(refresh)
	defer ticker.Stop()
	var previous time.Duration
	var updates uint64
	var carry float64
	var runErr error

loop:
	for {
		select {
		case <-ctx.Done():
			runErr = ctx.Err()
			break loop
		case err := <-done:
			return err
		case now := <-ticker.C:
			elapsed := now.Sub(start)
			records := plan.profile.RecordsBetween(previous, elapsed) + carry
			if records < 0 || math.IsNaN(records) || records >= math.Exp2(64) {
				runErr = errors.New("invalid number of planned metric updates")
				break loop
			}
			whole, remainder := math.Modf(records)
			if uint64(whole) > math.MaxUint64-updates {
				runErr = errors.New("metric updates exceed sequence limit")
				break loop
			}
			updates += uint64(whole)
			carry = remainder
			previous = elapsed
			if whole > 0 {
				if err := plan.publish(&handler, updates); err != nil {
					runErr = err
					break loop
				}
			}
		}
	}
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.Runtime.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return errors.Join(runErr, err, server.Close())
	}
	return runErr
}
