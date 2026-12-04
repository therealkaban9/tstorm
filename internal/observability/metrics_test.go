package observability

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRegistryExposesBoundedPipelineSeries(t *testing.T) {
	r := NewRegistry([]PipelineName{{Name: "synthetic\"logs", Signal: "logs"}})
	p := FromContext(r.Attach(t.Context()), "synthetic\"logs")
	p.Workers(2)
	p.Schedule(10, 8, 2, 1, 3, 192, 50*time.Millisecond)
	p.Work(8, 2, 7, 1, 0, 500, time.Second)
	var out bytes.Buffer
	if err := r.Write(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`tstorm_scheduled_total{pipeline="synthetic\"logs",signal="logs"} 10`,
		`tstorm_queue_bytes{pipeline="synthetic\"logs",signal="logs"} 192`,
		`tstorm_work_seconds_total{pipeline="synthetic\"logs",signal="logs"} 1`,
		`tstorm_dropped_total{pipeline="synthetic\"logs",signal="logs"} 3`,
		`tstorm_scheduler_lag_duration_seconds_bucket{pipeline="synthetic\"logs",signal="logs",le="0.01"} 0`,
		`tstorm_scheduler_lag_duration_seconds_bucket{pipeline="synthetic\"logs",signal="logs",le="0.1"} 1`,
		`tstorm_work_duration_seconds_bucket{pipeline="synthetic\"logs",signal="logs",le="+Inf"} 1`,
		`tstorm_work_duration_seconds_count{pipeline="synthetic\"logs",signal="logs"} 1`,
		`tstorm_work_duration_seconds_sum{pipeline="synthetic\"logs",signal="logs"} 1`,
		"tstorm_runtime_goroutines ",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %s in %s", want, &out)
		}
	}
	if FromContext(t.Context(), "synthetic\"logs") != nil {
		t.Fatal("registry leaked beyond attached context")
	}
}

func BenchmarkRecordWork(b *testing.B) {
	var pipeline Pipeline
	b.ReportAllocs()
	for b.Loop() {
		pipeline.Work(100, 1, 100, 0, 0, 4096, time.Millisecond)
	}
}
