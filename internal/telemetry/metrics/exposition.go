package metrics

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type TextFormat uint8

const (
	PrometheusText TextFormat = iota
	OpenMetricsText
)

const (
	PrometheusContentType  = "text/plain; version=0.0.4; charset=utf-8"
	OpenMetricsContentType = "application/openmetrics-text; version=1.0.0; charset=utf-8"
)

// Point holds one logical gauge, counter, histogram or summary observation.
type Point struct {
	Series    Series
	Timestamp time.Time
	Value     float64
	Count     uint64
	Sum       float64
	Buckets   []Bucket
	Quantiles []Quantile
}

// FamilySnapshot groups samples so metadata is emitted once before all of
// the family's series. A snapshot contains at most one point per series.
type FamilySnapshot struct {
	Family Family
	Points []Point
}

// AppendText appends one complete scrape payload and preserves the existing
// prefix on invalid data.
func AppendText(dst []byte, families []FamilySnapshot, format TextFormat) ([]byte, error) {
	if format != PrometheusText && format != OpenMetricsText {
		return dst, fmt.Errorf("unknown exposition format")
	}
	start := len(dst)
	names := make(map[string]bool, len(families))
	for _, snapshot := range families {
		var err error
		dst, err = appendFamily(dst, snapshot, format, names)
		if err != nil {
			return dst[:start], err
		}
	}
	if format == OpenMetricsText {
		dst = append(dst, "# EOF\n"...)
	}
	return dst, nil
}

func appendFamily(dst []byte, snapshot FamilySnapshot, format TextFormat, names map[string]bool) ([]byte, error) {
	f := snapshot.Family
	if err := validateFamily(f); err != nil {
		return dst, err
	}
	base := f.Name
	if format == OpenMetricsText && f.Kind == CounterKind {
		var found bool
		base, found = strings.CutSuffix(base, "_total")
		if !found || !metricName.MatchString(base) {
			return dst, fmt.Errorf("OpenMetrics counter %q requires a _total suffix", f.Name)
		}
	}
	actualNames := []string{base}
	if base != f.Name {
		actualNames = append(actualNames, f.Name)
	}
	if f.Kind == HistogramKind {
		actualNames = append(actualNames, base+"_bucket")
	}
	if f.Kind == HistogramKind || f.Kind == SummaryKind {
		actualNames = append(actualNames, base+"_sum", base+"_count")
	}
	for _, name := range actualNames {
		if names[name] {
			return dst, fmt.Errorf("duplicate exposition metric name %q", name)
		}
		names[name] = true
	}
	if f.Help != "" {
		dst = append(dst, "# HELP "...)
		dst = append(dst, base...)
		dst = append(dst, ' ')
		dst = appendEscaped(dst, f.Help, false)
		dst = append(dst, '\n')
	}
	dst = append(dst, "# TYPE "...)
	dst = append(dst, base...)
	dst = append(dst, ' ')
	dst = append(dst, string(f.Kind)...)
	dst = append(dst, '\n')
	if format == OpenMetricsText && f.Unit != "" {
		if !labelName.MatchString(f.Unit) || !strings.HasSuffix(base, "_"+f.Unit) {
			return dst, fmt.Errorf("metric family %q does not match its OpenMetrics unit", base)
		}
		dst = append(dst, "# UNIT "...)
		dst = append(dst, base...)
		dst = append(dst, ' ')
		dst = append(dst, f.Unit...)
		dst = append(dst, '\n')
	}

	seen := make(map[string]bool, len(snapshot.Points))
	for _, point := range snapshot.Points {
		if point.Series.key == "" || point.Series.family != f || seen[point.Series.key] {
			return dst, fmt.Errorf("invalid or duplicate point for family %q", f.Name)
		}
		seen[point.Series.key] = true
		var err error
		dst, err = appendPoint(dst, point, format)
		if err != nil {
			return dst, err
		}
	}
	return dst, nil
}

func appendPoint(dst []byte, p Point, format TextFormat) ([]byte, error) {
	var text [32]byte
	name := p.Series.family.Name
	switch p.Series.family.Kind {
	case CounterKind, GaugeKind:
		if p.Series.family.Kind == CounterKind && (p.Value < 0 || !finite(p.Value)) {
			return dst, fmt.Errorf("invalid counter value for %q", name)
		}
		return appendLine(dst, name, "", p, "", 0, strconv.AppendFloat(text[:0], p.Value, 'g', -1, 64), format), nil
	case HistogramKind:
		if len(p.Buckets) == 0 || !math.IsInf(p.Buckets[len(p.Buckets)-1].UpperBound, 1) ||
			p.Buckets[len(p.Buckets)-1].Cumulative != p.Count {
			return dst, fmt.Errorf("histogram %q requires +Inf bucket equal to count", name)
		}
		previous := math.Inf(-1)
		var count uint64
		for i, bucket := range p.Buckets {
			if math.IsNaN(bucket.UpperBound) || bucket.UpperBound <= previous ||
				bucket.Cumulative < count || bucket.Cumulative > p.Count ||
				(i < len(p.Buckets)-1 && !finite(bucket.UpperBound)) {
				return dst, fmt.Errorf("invalid histogram buckets for %q", name)
			}
			dst = appendLine(dst, name, "_bucket", p, "le", bucket.UpperBound,
				strconv.AppendUint(text[:0], bucket.Cumulative, 10), format)
			previous, count = bucket.UpperBound, bucket.Cumulative
		}
	case SummaryKind:
		last := -1.0
		for _, q := range p.Quantiles {
			if !finite(q.Phi) || q.Phi < 0 || q.Phi > 1 || q.Phi <= last ||
				(p.Count == 0 && !math.IsNaN(q.Value)) || (p.Count > 0 && !finite(q.Value)) {
				return dst, fmt.Errorf("invalid summary quantiles for %q", name)
			}
			dst = appendLine(dst, name, "", p, "quantile", q.Phi,
				strconv.AppendFloat(text[:0], q.Value, 'g', -1, 64), format)
			last = q.Phi
		}
	}
	if !finite(p.Sum) || (p.Count == 0 && p.Sum != 0) {
		return dst, fmt.Errorf("invalid cumulative sum for %q", name)
	}
	dst = appendLine(dst, name, "_sum", p, "", 0, strconv.AppendFloat(text[:0], p.Sum, 'g', -1, 64), format)
	dst = appendLine(dst, name, "_count", p, "", 0, strconv.AppendUint(text[:0], p.Count, 10), format)
	return dst, nil
}

func appendLine(dst []byte, name, suffix string, p Point, extra string, extraValue float64, text []byte, format TextFormat) []byte {
	dst = append(dst, name...)
	dst = append(dst, suffix...)
	if len(p.Series.labels) > 0 || extra != "" {
		dst = append(dst, '{')
		for i, label := range p.Series.labels {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, label.Name...)
			dst = append(dst, '=', '"')
			dst = appendEscaped(dst, label.Value, true)
			dst = append(dst, '"')
		}
		if extra != "" {
			if len(p.Series.labels) > 0 {
				dst = append(dst, ',')
			}
			dst = append(dst, extra...)
			dst = append(dst, '=', '"')
			dst = strconv.AppendFloat(dst, extraValue, 'g', -1, 64)
			dst = append(dst, '"')
		}
		dst = append(dst, '}')
	}
	dst = append(dst, ' ')
	dst = append(dst, text...)
	if !p.Timestamp.IsZero() {
		dst = append(dst, ' ')
		if format == OpenMetricsText {
			dst = appendSeconds(dst, p.Timestamp)
		} else {
			dst = strconv.AppendInt(dst, p.Timestamp.UnixMilli(), 10)
		}
	}
	return append(dst, '\n')
}

func appendSeconds(dst []byte, stamp time.Time) []byte {
	seconds, nanos := stamp.Unix(), stamp.Nanosecond()
	if seconds < 0 && nanos > 0 {
		dst = append(dst, '-')
		seconds, nanos = -(seconds + 1), 1_000_000_000-nanos
	}
	dst = strconv.AppendInt(dst, seconds, 10)
	if nanos > 0 {
		dst = append(dst, '.')
		for divisor := 100_000_000; divisor > 0; divisor /= 10 {
			dst = append(dst, byte('0'+nanos/divisor))
			nanos %= divisor
			if nanos == 0 {
				break
			}
		}
	}
	return dst
}

func appendEscaped(dst []byte, value string, quote bool) []byte {
	for i := 0; i < len(value); i++ {
		switch value[i] {
		case '\\':
			dst = append(dst, '\\', '\\')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '"':
			if quote {
				dst = append(dst, '\\')
			}
			dst = append(dst, '"')
		default:
			dst = append(dst, value[i])
		}
	}
	return dst
}
