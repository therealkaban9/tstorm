package metrics

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestTextExposition(t *testing.T) {
	family := Family{Name: "request_seconds", Kind: HistogramKind, Help: "first\nsecond", Unit: "seconds"}
	series, err := NewSeries(family, []Label{{Name: "service", Value: "a\"b\\c\nd"}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := []FamilySnapshot{{
		Family: family,
		Points: []Point{{Series: series, Timestamp: time.Unix(-1, 500_000_000),
			Buckets: []Bucket{{UpperBound: 1, Cumulative: 1}, {UpperBound: math.Inf(1), Cumulative: 2}}, Count: 2, Sum: 3}},
	}}
	prom, err := AppendText(nil, snapshot, PrometheusText)
	if err != nil {
		t.Fatal(err)
	}
	const promWant = `# HELP request_seconds first\nsecond
# TYPE request_seconds histogram
request_seconds_bucket{service="a\"b\\c\nd",le="1"} 1 -500
request_seconds_bucket{service="a\"b\\c\nd",le="+Inf"} 2 -500
request_seconds_sum{service="a\"b\\c\nd"} 3 -500
request_seconds_count{service="a\"b\\c\nd"} 2 -500
`
	if string(prom) != promWant {
		t.Fatalf("Prometheus exposition:\n%s\nwant:\n%s", prom, promWant)
	}

	open, err := AppendText(nil, snapshot, OpenMetricsText)
	if err != nil {
		t.Fatal(err)
	}
	openWant := strings.ReplaceAll(promWant, " -500\n", " -0.5\n")
	openWant = strings.Replace(openWant, "# TYPE request_seconds histogram\n", "# TYPE request_seconds histogram\n# UNIT request_seconds seconds\n", 1) + "# EOF\n"
	if string(open) != openWant {
		t.Fatalf("OpenMetrics exposition:\n%s\nwant:\n%s", open, openWant)
	}
}

func TestCounterAndSummaryExposition(t *testing.T) {
	counter := Family{Name: "messages_total", Kind: CounterKind}
	summary := Family{Name: "response_seconds", Kind: SummaryKind, Unit: "seconds"}
	counterSeries, err := NewSeries(counter, nil)
	if err != nil {
		t.Fatal(err)
	}
	summarySeries, err := NewSeries(summary, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := AppendText(nil, []FamilySnapshot{
		{Family: counter, Points: []Point{{Series: counterSeries, Value: 7}}},
		{Family: summary, Points: []Point{{Series: summarySeries, Quantiles: []Quantile{{.5, 2}}, Count: 3, Sum: 6}}},
	}, OpenMetricsText)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# TYPE messages counter\nmessages_total 7\n",
		"response_seconds{quantile=\"0.5\"} 2\n",
		"response_seconds_sum 6\nresponse_seconds_count 3\n# EOF\n",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestExpositionRejectsInvalidSnapshot(t *testing.T) {
	family := Family{Name: "request_seconds", Kind: HistogramKind}
	series, err := NewSeries(family, nil)
	if err != nil {
		t.Fatal(err)
	}
	invalid := []FamilySnapshot{{Family: family, Points: []Point{{Series: series, Count: 1}}}}
	if got, err := AppendText([]byte("prefix"), invalid, OpenMetricsText); err == nil || string(got) != "prefix" {
		t.Fatalf("append result = %q, err = %v", got, err)
	}
}

func BenchmarkTextExposition(b *testing.B) {
	family := Family{Name: "requests_total", Kind: CounterKind}
	series, err := NewSeries(family, []Label{{"service", "worker"}, {"region", "local"}})
	if err != nil {
		b.Fatal(err)
	}
	points := []FamilySnapshot{{Family: family, Points: []Point{{Series: series, Value: 10}}}}
	buffer, err := AppendText(nil, points, PrometheusText)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(buffer)))
	for b.Loop() {
		buffer, err = AppendText(buffer[:0], points, PrometheusText)
		if err != nil {
			b.Fatal(err)
		}
	}
}
