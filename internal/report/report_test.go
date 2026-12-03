package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFinalReport(t *testing.T) {
	start := time.Unix(100, 0).UTC()
	effective := []byte("apiVersion: tstorm/v1")
	metadata := NewMetadata("local", 4, effective, start)
	metadata.Finish(start.Add(time.Second), context.Canceled, false)
	path := filepath.Join(t.TempDir(), "report.json")
	if err := WriteFile(path, metadata); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got Metadata
	if err := json.Unmarshal(output, &got); err != nil || got.ConfigSHA256 != metadata.ConfigSHA256 ||
		len(got.ConfigSHA256) != 64 || got.ElapsedMS != 1000 || got.ExitReason != "interrupted" {
		t.Fatalf("report=%+v err=%v", got, err)
	}
	if err := WriteFile(path, make(chan struct{})); err == nil {
		t.Fatal("invalid report unexpectedly encoded")
	}
	current, err := os.ReadFile(path)
	if err != nil || string(current) != string(output) {
		t.Fatalf("failed encoding changed previous report: %s (%v)", current, err)
	}
}

func TestLatencyMerge(t *testing.T) {
	var a, b Latency
	a.Observe(10)
	a.Observe(30)
	b.Observe(50)
	a.Merge(b)
	if median, tail := a.QuantileUpperNS(50), a.QuantileUpperNS(99); median != 31 || tail != 63 {
		t.Fatalf("p50=%d p99=%d", median, tail)
	}
	var resources Resources
	resources.Observe()
	if resources.PeakGoroutines == 0 || resources.PeakHeapBytes == 0 {
		t.Fatalf("runtime observations missing: %+v", resources)
	}
}
