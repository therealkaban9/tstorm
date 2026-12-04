package localrun

import (
	"time"

	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	common "go.opentelemetry.io/proto/otlp/common/v1"
	metric "go.opentelemetry.io/proto/otlp/metrics/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"

	"tstorm/internal/telemetry/metrics"
)

func scalarOTLPRequest(service string, start int64, slots []metricSlot, indices []int) *collector.ExportMetricsServiceRequest {
	scope := &metric.ScopeMetrics{Scope: &common.InstrumentationScope{Name: "tstorm"}}
	var sum *metric.Sum
	var gauge *metric.Gauge
	var labels []metrics.Label
	for _, index := range indices {
		slot := slots[index]
		family := slot.model.Family()
		labels = slot.model.Labels(labels[:0])
		attrs := make([]*common.KeyValue, 0, len(labels))
		for _, label := range labels {
			attrs = append(attrs, &common.KeyValue{Key: label.Name, Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: label.Value}}})
		}
		for _, s := range slot.series.Samples {
			point := &metric.NumberDataPoint{Attributes: attrs, TimeUnixNano: uint64(time.UnixMilli(s.TimestampMS).UnixNano()),
				Value: &metric.NumberDataPoint_AsDouble{AsDouble: s.Value}}
			if slot.kind == metrics.CounterKind {
				if sum == nil {
					sum = &metric.Sum{IsMonotonic: true, AggregationTemporality: metric.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE}
					scope.Metrics = append(scope.Metrics, &metric.Metric{Name: family.Name, Description: family.Help, Unit: family.Unit, Data: &metric.Metric_Sum{Sum: sum}})
				}
				point.StartTimeUnixNano = uint64(time.UnixMilli(start).UnixNano())
				sum.DataPoints = append(sum.DataPoints, point)
			} else {
				if gauge == nil {
					gauge = &metric.Gauge{}
					scope.Metrics = append(scope.Metrics, &metric.Metric{Name: family.Name, Description: family.Help, Unit: family.Unit, Data: &metric.Metric_Gauge{Gauge: gauge}})
				}
				gauge.DataPoints = append(gauge.DataPoints, point)
			}
		}
	}
	return &collector.ExportMetricsServiceRequest{ResourceMetrics: []*metric.ResourceMetrics{{
		Resource:     &resource.Resource{Attributes: []*common.KeyValue{{Key: "service.name", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: service}}}}},
		ScopeMetrics: []*metric.ScopeMetrics{scope},
	}}}
}
