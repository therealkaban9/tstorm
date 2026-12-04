package localrun

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"time"

	"tstorm/internal/config"
	"tstorm/internal/scheduler"
	"tstorm/internal/telemetry/metrics"
)

type scrapePlan struct {
	families   []metrics.FamilySnapshot
	profile    scheduler.Integrator
	counter    metrics.Counter
	gauge      metrics.Gauge
	histogram  metrics.Histogram
	summary    metrics.Summary
	series     uint64
	limit      int64
	churnRate  float64
	churnState []churnSlot
	target     config.Exporter
}

func makeScrapePlan(cfg config.Scenario) (scrapePlan, error) {
	if err := config.Validate(cfg); err != nil {
		return scrapePlan{}, err
	}
	if len(cfg.Pipelines) != 1 || cfg.Pipelines[0].Signal != "metrics" || cfg.Scheduler.Mode != "open_loop" {
		return scrapePlan{}, fmt.Errorf("serve prometheus requires one open_loop metrics pipeline")
	}
	p := cfg.Pipelines[0]
	if len(p.Exporters) != 1 {
		return scrapePlan{}, fmt.Errorf("serve prometheus requires one scrape or file exporter")
	}
	target := cfg.Exporters[p.Exporters[0]]
	if target.Type != "scrape" && target.Type != "file" {
		return scrapePlan{}, fmt.Errorf("serve prometheus requires a scrape or file exporter")
	}
	if target.Type == "file" && (target.Compression != "" ||
		(target.Encoding != "" && target.Encoding != "prometheus_text" && target.Encoding != "openmetrics_text")) {
		return scrapePlan{}, fmt.Errorf("metrics snapshot file requires prometheus_text or openmetrics_text without compression")
	}
	if cfg.Observability.Metrics.Enabled || cfg.Observability.Health.Enabled || cfg.Observability.Pprof.Enabled ||
		cfg.Report.Enabled || cfg.Runtime.GOMAXPROCS != 0 {
		return scrapePlan{}, fmt.Errorf("serve prometheus supports the synthetic scrape endpoint only")
	}
	plan, err := makeMetricCatalog(cfg, p, true)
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
	plan.target = target
	return plan, nil
}

func makeScalarCatalog(cfg config.Scenario, p config.Pipeline) (scrapePlan, error) {
	return makeMetricCatalog(cfg, p, false)
}

func makeMetricCatalog(cfg config.Scenario, p config.Pipeline, allowComposite bool) (scrapePlan, error) {
	g := cfg.Generators[p.Generator]
	if len(g.Presets) != 0 || (!allowComposite && g.Cardinality.ChurnPerSecond != 0) || g.ExemplarRatio != 0 {
		return scrapePlan{}, fmt.Errorf("metrics mode supports a fixed series catalog")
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
	type metricFamilySpec struct {
		family metrics.Family
		width  int
		weight float64
		count  int
	}
	specs := []metricFamilySpec{
		{family: metrics.Family{Name: "synthetic_requests_total", Kind: metrics.CounterKind, Help: "Synthetic requests"}, width: 1, weight: 1},
		{family: metrics.Family{Name: "synthetic_queue_depth", Kind: metrics.GaugeKind, Help: "Synthetic queue depth"}, width: 1, weight: 1},
	}
	bounds := []float64{0.005, 0.01, 0.025, 0.1, 0.5}
	quantiles := []float64{0.5, 0.9, 0.99}
	if allowComposite {
		specs = append(specs,
			metricFamilySpec{family: metrics.Family{Name: "synthetic_request_duration_seconds", Kind: metrics.HistogramKind, Help: "Synthetic request duration", Unit: "seconds"}, width: len(bounds) + 3},
			metricFamilySpec{family: metrics.Family{Name: "synthetic_processing_duration_seconds", Kind: metrics.SummaryKind, Help: "Synthetic processing duration", Unit: "seconds"}, width: len(quantiles) + 2},
		)
	}
	if len(g.MetricTypes) > 0 {
		known := 0
		for i := range specs {
			weight, exists := g.MetricTypes[string(specs[i].family.Kind)]
			specs[i].weight = weight
			if exists {
				known++
			}
			if weight < 0 || math.IsNaN(weight) || math.IsInf(weight, 0) {
				return scrapePlan{}, fmt.Errorf("invalid %s metric weight", specs[i].family.Kind)
			}
		}
		if known != len(g.MetricTypes) {
			return scrapePlan{}, fmt.Errorf("unsupported metric type in selected export mode")
		}
	}
	var total float64
	for _, spec := range specs {
		total += spec.weight
	}
	if total <= 0 || math.IsInf(total, 0) {
		return scrapePlan{}, fmt.Errorf("combined metric weight must be positive and finite")
	}
	churnRate := g.Cardinality.ChurnPerSecond
	if churnRate > 0 {
		if _, exists := g.Labels["generation"]; exists {
			return scrapePlan{}, fmt.Errorf("generation label is reserved for churn")
		}
	}
	labelNames := slices.Sorted(maps.Keys(g.Labels))
	labelCapacity := series
	bytesPerSample := int64(64)
	if len(labelNames) > 0 {
		labelCapacity = 1
		for _, name := range labelNames {
			cardinality := g.Labels[name].Cardinality
			if labelCapacity > series/cardinality {
				labelCapacity = series
			} else {
				labelCapacity *= cardinality
			}
			bytesPerSample += int64(len(name) + 4 + len(strconv.Itoa(cardinality-1)))
		}
	}
	if churnRate > 0 {
		bytesPerSample += 34
	}
	var cumulative float64
	var assigned int
	var expanded int64
	for i := range specs {
		cumulative += specs[i].weight
		next := int(math.Round(float64(series) * (cumulative / total)))
		count := next - assigned
		if count > labelCapacity {
			return scrapePlan{}, fmt.Errorf("label domains cannot represent %d series for %s", count, specs[i].family.Name)
		}
		specs[i].count = count
		assigned = next
		expanded += int64(count) * int64(specs[i].width)
	}
	if expanded > mem/max(512, bytesPerSample*4) || expanded > limit/bytesPerSample {
		return scrapePlan{}, fmt.Errorf("scrape catalog exceeds configured memory or payload budget")
	}

	counter, err := metrics.NewCounter(1, 0)
	if err != nil {
		return scrapePlan{}, err
	}
	gauge, err := metrics.NewGauge(0, 100, uint64(cfg.Runtime.Seed))
	if err != nil {
		return scrapePlan{}, err
	}
	plan := scrapePlan{counter: counter, gauge: gauge, series: uint64(series), limit: limit, churnRate: churnRate}
	if churnRate > 0 {
		plan.churnState = make([]churnSlot, series)
	}
	if allowComposite && (specs[2].count > 0 || specs[3].count > 0) {
		observations, err := metrics.NewObservations([]float64{0.002, 0.004, 0.012, 0.018, 0.050, 0.270, 0.600})
		if err != nil {
			return scrapePlan{}, err
		}
		plan.histogram, err = metrics.NewHistogram(observations, bounds)
		if err != nil {
			return scrapePlan{}, err
		}
		plan.summary, err = metrics.NewSummary(observations, quantiles)
		if err != nil {
			return scrapePlan{}, err
		}
	}
	labels := make([]metrics.Label, max(1, len(labelNames)))
	if churnRate > 0 {
		labels = append(labels, metrics.Label{Name: "generation", Value: "0"})
	}
	for _, spec := range specs {
		if spec.count == 0 {
			continue
		}
		snapshot := metrics.FamilySnapshot{Family: spec.family, Points: make([]metrics.Point, 0, spec.count)}
		for index := range spec.count {
			if len(labelNames) == 0 {
				labels[0] = metrics.Label{Name: "series", Value: strconv.Itoa(index)}
			} else {
				digits := index
				for i, name := range labelNames {
					cardinality := g.Labels[name].Cardinality
					labels[i] = metrics.Label{Name: name, Value: strconv.Itoa(digits % cardinality)}
					digits /= cardinality
				}
			}
			series, err := metrics.NewSeries(spec.family, labels)
			if err != nil {
				return scrapePlan{}, err
			}
			snapshot.Points = append(snapshot.Points, metrics.Point{Series: series})
		}
		plan.families = append(plan.families, snapshot)
	}
	return plan, nil
}

type snapshotPublisher interface {
	PublishBounded([]metrics.FamilySnapshot, int64) error
}

func (p scrapePlan) publish(handler snapshotPublisher, updates uint64) error {
	var index uint64
	for _, family := range p.families {
		for i := range family.Points {
			ordinal := p.ordinal(updates, index)
			if p.churnRate > 0 {
				ordinal -= p.churnState[index].baseUpdates
			}
			point := &family.Points[i]
			switch family.Family.Kind {
			case metrics.CounterKind:
				point.Value = p.counter.Value(ordinal)
			case metrics.GaugeKind:
				point.Value = p.gauge.Value(index + ordinal*p.series)
			case metrics.HistogramKind:
				point.Count = ordinal
				point.Buckets, point.Sum = p.histogram.Snapshot(point.Buckets[:0], ordinal)
			case metrics.SummaryKind:
				point.Count = ordinal
				point.Quantiles, point.Sum = p.summary.Snapshot(point.Quantiles[:0], ordinal)
			}
			index++
		}
	}
	return handler.PublishBounded(p.families, p.limit)
}

// ServePrometheus publishes local synthetic snapshots to HTTP or a file.
// Refresh drives the cadence independently of when clients read snapshots.
func ServePrometheus(ctx context.Context, cfg config.Scenario, address string, refresh time.Duration) error {
	if refresh <= 0 {
		return fmt.Errorf("positive refresh interval is required")
	}
	plan, err := makeScrapePlan(cfg)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if plan.target.Type == "file" {
		format := metrics.PrometheusText
		if plan.target.Encoding == "openmetrics_text" {
			format = metrics.OpenMetricsText
		}
		file := &snapshotFile{path: plan.target.Path, format: format}
		if err := plan.publish(file, 0); err != nil {
			return err
		}
		return plan.refresh(ctx, refresh, file, nil)
	}
	if address == "" {
		return fmt.Errorf("scrape address is required")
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
	runErr := plan.refresh(ctx, refresh, &handler, done)
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.Runtime.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return errors.Join(runErr, err, server.Close())
	}
	return runErr
}

func (plan scrapePlan) refresh(ctx context.Context, refresh time.Duration, publisher snapshotPublisher, done <-chan error) error {
	start := time.Now()
	ticker := time.NewTicker(refresh)
	defer ticker.Stop()
	var previous time.Duration
	var updates, rotations uint64
	var carry float64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			return err
		case now := <-ticker.C:
			elapsed := now.Sub(start)
			records := plan.profile.RecordsBetween(previous, elapsed) + carry
			if records < 0 || math.IsNaN(records) || records >= math.Exp2(64) {
				return errors.New("invalid number of planned metric updates")
			}
			whole, remainder := math.Modf(records)
			if uint64(whole) > math.MaxUint64-updates {
				return errors.New("metric updates exceed sequence limit")
			}
			updates += uint64(whole)
			carry = remainder
			previous = elapsed
			currentRotations := rotations
			if plan.churnRate > 0 {
				changes := elapsed.Seconds() * plan.churnRate
				if changes >= math.Exp2(64) {
					return fmt.Errorf("metric churn exceeds sequence limit")
				}
				currentRotations = uint64(changes)
				if currentRotations > rotations {
					if err := plan.rotate(updates, currentRotations); err != nil {
						return err
					}
				}
			}
			if whole > 0 || currentRotations > rotations {
				rotations = currentRotations
				if err := plan.publish(publisher, updates); err != nil {
					return err
				}
			}
		}
	}
}
