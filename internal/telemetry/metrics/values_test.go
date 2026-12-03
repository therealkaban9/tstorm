package metrics

import (
	"math"
	"slices"
	"testing"
)

func TestCounterAndGauge(t *testing.T) {
	counter, err := NewCounter(2, 4)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{0, 2, 4, 6, 0, 2} {
		if got := counter.Value(uint64(i)); got != want {
			t.Errorf("counter[%d] = %v, want %v", i, got, want)
		}
	}
	gauge, err := NewGauge(-5, 5, 42)
	if err != nil {
		t.Fatal(err)
	}
	for ordinal := range uint64(100) {
		first, second := gauge.Value(ordinal), gauge.Value(ordinal)
		if first < -5 || first > 5 || first != second {
			t.Errorf("invalid gauge values %v and %v", first, second)
		}
	}
}

func TestHistogramAndSummary(t *testing.T) {
	distribution, err := NewObservations([]float64{1, 2, 4, 8})
	if err != nil {
		t.Fatal(err)
	}
	hist, err := NewHistogram(distribution, []float64{1, 3, 5})
	if err != nil {
		t.Fatal(err)
	}
	buckets, sum := hist.Snapshot(make([]Bucket, 0, 4), 6)
	want := []Bucket{{1, 2}, {3, 4}, {5, 5}, {math.Inf(1), 6}}
	if !slices.Equal(buckets, want) || sum != 18 {
		t.Fatalf("buckets=%v sum=%v, want %v and 18", buckets, sum, want)
	}
	summary, err := NewSummary(distribution, []float64{0, .5, .99, 1})
	if err != nil {
		t.Fatal(err)
	}
	quantiles, sum := summary.Snapshot(nil, 6)
	if want := []Quantile{{0, 1}, {.5, 2}, {.99, 8}, {1, 8}}; !slices.Equal(quantiles, want) || sum != 18 {
		t.Fatalf("quantiles=%v sum=%v, want %v and 18", quantiles, sum, want)
	}
	quantiles, sum = summary.Snapshot(quantiles[:0], 0)
	if !math.IsNaN(quantiles[1].Value) || sum != 0 {
		t.Fatalf("empty summary quantiles=%v sum=%v", quantiles, sum)
	}
}

func TestSeriesIdentityAndCatalog(t *testing.T) {
	family := Family{Name: "test_requests_total", Kind: CounterKind}
	a, err := NewSeries(family, []Label{{"service", "worker"}, {"region", "local"}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewSeries(family, []Label{{"region", "local"}, {"service", "worker"}})
	if err != nil || a.Key() != b.Key() {
		t.Fatalf("label order changed identity: %v", err)
	}
	if _, err := NewCatalog([]Series{a, b}, 2); err == nil {
		t.Fatal("duplicate series accepted")
	}
	labels := b.Labels(nil)
	labels[0].Value = "west"
	c, err := NewSeries(family, labels)
	if err != nil || a.Key() == c.Key() || b.Labels(nil)[0].Value != "local" {
		t.Fatalf("mutable label slice changed identity: %v", err)
	}
	if _, err := NewCatalog([]Series{a, c}, 1); err == nil {
		t.Fatal("series limit was ignored")
	}
	catalog, err := NewCatalog([]Series{a, c}, 2)
	if err != nil {
		t.Fatal(err)
	}
	got, ordinal := catalog.At(3)
	if got.Key() != c.Key() || ordinal != 1 {
		t.Fatalf("sequence mapped to %q ordinal %d", got.Key(), ordinal)
	}
}

func FuzzSeriesIdentity(f *testing.F) {
	f.Add("x", "different:label\x00")
	f.Add("a:b", "a")
	f.Fuzz(func(t *testing.T, x, y string) {
		family := Family{Name: "metric_total", Kind: CounterKind}
		a, errA := NewSeries(family, []Label{{"first", x}, {"second", y}})
		b, errB := NewSeries(family, []Label{{"second", y}, {"first", x}})
		if (errA == nil) != (errB == nil) || (errA == nil && a.Key() != b.Key()) {
			t.Fatal("label order changed validity or identity")
		}
		c, err := NewSeries(family, []Label{{"first", y}, {"second", x}})
		if x != y && errA == nil && err == nil && a.Key() == c.Key() {
			t.Fatal("distinct labels share an identity")
		}
	})
}

func BenchmarkHistogramSnapshot(b *testing.B) {
	distribution, err := NewObservations([]float64{.001, .01, .1, 1, 3})
	if err != nil {
		b.Fatal(err)
	}
	hist, err := NewHistogram(distribution, []float64{.005, .05, .5, 2})
	if err != nil {
		b.Fatal(err)
	}
	dst := make([]Bucket, 0, 5)
	var count uint64
	b.ReportAllocs()
	for b.Loop() {
		count++
		dst, _ = hist.Snapshot(dst[:0], count)
	}
}
