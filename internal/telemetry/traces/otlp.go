package traces

import (
	"slices"

	common "go.opentelemetry.io/proto/otlp/common/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	otlp "go.opentelemetry.io/proto/otlp/trace/v1"
)

// AppendOTLP appends one trace's resource groups. The payload owns its IDs.
func AppendOTLP(dst []*otlp.ResourceSpans, trace Trace) []*otlp.ResourceSpans {
	groups := make(map[string]*otlp.ScopeSpans)
	traceID := slices.Clone(trace.ID[:])
	for _, s := range trace.Spans {
		scope := groups[s.Service]
		if scope == nil {
			scope = &otlp.ScopeSpans{Scope: &common.InstrumentationScope{Name: "tstorm"}}
			groups[s.Service] = scope
			dst = append(dst, &otlp.ResourceSpans{
				Resource:   &resource.Resource{Attributes: []*common.KeyValue{{Key: "service.name", Value: &common.AnyValue{Value: &common.AnyValue_StringValue{StringValue: s.Service}}}}},
				ScopeSpans: []*otlp.ScopeSpans{scope},
			})
		}
		span := &otlp.Span{
			TraceId: traceID, SpanId: slices.Clone(s.ID[:]), Name: s.Operation,
			StartTimeUnixNano: uint64(s.Start.UnixNano()), EndTimeUnixNano: uint64(s.End.UnixNano()),
			Kind: otlp.Span_SPAN_KIND_CLIENT,
		}
		if s.ParentID != ([8]byte{}) {
			span.ParentSpanId = slices.Clone(s.ParentID[:])
		} else {
			span.Kind = otlp.Span_SPAN_KIND_SERVER
		}
		if s.Failed {
			span.Status = &otlp.Status{Code: otlp.Status_STATUS_CODE_ERROR, Message: "synthetic error"}
		}
		scope.Spans = append(scope.Spans, span)
	}
	return dst
}
