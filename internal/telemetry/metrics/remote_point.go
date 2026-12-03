package metrics

import (
	"fmt"
	"math"
	"slices"
	"strconv"
)

// ExpandRemotePoint translates a logical metric point into physical Remote
// Write series. Reuse the resulting label descriptors across subsequent writes.
func ExpandRemotePoint(point Point) ([]RemoteSeries, error) {
	if point.Series.key == "" || point.Timestamp.IsZero() {
		return nil, fmt.Errorf("remote write point requires an initialized series and timestamp")
	}
	family := point.Series.Family()
	stamp := point.Timestamp.UnixMilli()
	if family.Kind == CounterKind || family.Kind == GaugeKind {
		s, err := NewRemoteSeries(point.Series, []RemoteSample{{TimestampMS: stamp, Value: point.Value}})
		if err != nil {
			return nil, err
		}
		return []RemoteSeries{s}, nil
	}

	physical := make([]RemoteSeries, 0, len(point.Buckets)+len(point.Quantiles)+2)
	add := func(suffix string, extra Label, value float64) error {
		labels := point.Series.labels
		if extra.Name != "" {
			labels = append(slices.Clone(labels), extra)
		}
		series, err := NewSeries(Family{Name: family.Name + suffix, Kind: GaugeKind}, labels)
		if err != nil {
			return err
		}
		encoded, err := NewRemoteSeries(series, []RemoteSample{{TimestampMS: stamp, Value: value}})
		if err != nil {
			return err
		}
		physical = append(physical, encoded)
		return nil
	}

	switch family.Kind {
	case HistogramKind:
		if len(point.Buckets) == 0 || !math.IsInf(point.Buckets[len(point.Buckets)-1].UpperBound, 1) ||
			point.Buckets[len(point.Buckets)-1].Cumulative != point.Count {
			return nil, fmt.Errorf("histogram %q requires +Inf bucket equal to count", family.Name)
		}
		last, count := math.Inf(-1), uint64(0)
		for _, bucket := range point.Buckets {
			if math.IsNaN(bucket.UpperBound) || bucket.UpperBound <= last ||
				bucket.Cumulative < count || bucket.Cumulative > point.Count {
				return nil, fmt.Errorf("invalid histogram buckets for %q", family.Name)
			}
			label := Label{Name: "le", Value: strconv.FormatFloat(bucket.UpperBound, 'g', -1, 64)}
			if err := add("_bucket", label, float64(bucket.Cumulative)); err != nil {
				return nil, err
			}
			last, count = bucket.UpperBound, bucket.Cumulative
		}
	case SummaryKind:
		last := -1.0
		for _, quantile := range point.Quantiles {
			if !finite(quantile.Phi) || quantile.Phi < 0 || quantile.Phi > 1 || quantile.Phi <= last ||
				(point.Count == 0 && !math.IsNaN(quantile.Value)) || (point.Count > 0 && !finite(quantile.Value)) {
				return nil, fmt.Errorf("invalid summary quantiles for %q", family.Name)
			}
			label := Label{Name: "quantile", Value: strconv.FormatFloat(quantile.Phi, 'g', -1, 64)}
			if err := add("", label, quantile.Value); err != nil {
				return nil, err
			}
			last = quantile.Phi
		}
	}
	if !finite(point.Sum) || (point.Count == 0 && point.Sum != 0) {
		return nil, fmt.Errorf("invalid cumulative sum for %q", family.Name)
	}
	if err := add("_sum", Label{}, point.Sum); err != nil {
		return nil, err
	}
	if err := add("_count", Label{}, float64(point.Count)); err != nil {
		return nil, err
	}
	return physical, nil
}
