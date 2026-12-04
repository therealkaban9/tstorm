package logs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSyntheticBodies(t *testing.T) {
	record := Record{Timestamp: time.Unix(0, 0), Message: "test message", HasSequence: true, Sequence: 42}
	tests := map[string]string{
		"java.log4j":            "INFO [worker-1]",
		"java.logback":          "[worker-1] INFO",
		"java.stacktrace":       "\nCaused by:",
		"json":                  "test message",
		"logfmt":                "sequence=42",
		"nginx.access.combined": `512 "-" "tstorm"`,
		"nginx.access.common":   `"GET /items/42 HTTP/1.1"`,
		"nginx.access.json":     `"request_id":42`,
		"nginx.error":           "upstream timed out",
		"python.celery":         "jobs.sync[42]",
		"python.traceback":      "\nRuntimeError:",
		"python.worker":         "INFO worker test message",
		"syslog":                "<14>1 1970-01-01",
	}
	if len(tests) != len(StyleNames()) {
		t.Fatal("missing style fixtures")
	}
	for _, name := range StyleNames() {
		t.Run(name, func(t *testing.T) {
			body := AppendBody(nil, name, record)
			if want := tests[name]; want == "" || !bytes.Contains(body, []byte(want)) {
				t.Fatalf("body=%q want %q", body, want)
			}
			r := record
			r.Message = string(body)
			wire, err := AppendNDJSON(nil, r, 4096)
			if err != nil || bytes.Count(wire, []byte("\n")) != 1 || !json.Valid(wire) {
				t.Fatalf("wire=%q err=%v", wire, err)
			}
		})
	}
}

func TestWeightedStyles(t *testing.T) {
	s, err := NewStyles([]StyleWeight{{"json", 3}, {"nginx.error", 1}})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for sequence := range uint64(10000) {
		name := s.Select(42, sequence)
		if name != s.Select(42, sequence) {
			t.Fatal("selection changed")
		}
		if strings.HasPrefix(name, "nginx") {
			count++
		}
	}
	if count < 2200 || count > 2800 {
		t.Fatalf("unexpected nginx weight: got %d", count)
	}
	if _, err := NewStyles([]StyleWeight{{"unknown", 1}}); err == nil {
		t.Fatal("unknown style accepted")
	}
}

func BenchmarkSyntheticStacktrace(b *testing.B) {
	dst := make([]byte, 0, 256)
	record := Record{Timestamp: time.Unix(0, 0)}
	b.ReportAllocs()
	for b.Loop() {
		dst = AppendBody(dst[:0], "java.stacktrace", record)
	}
}

func TestSeverityWeights(t *testing.T) {
	levels, err := NewSeverities(map[string]float64{"debug": 0, "info": 3, "error": 1})
	if err != nil {
		t.Fatal(err)
	}
	var failures int
	for sequence := range uint64(4096) {
		switch level := levels.Select(17, sequence); level {
		case "ERROR":
			failures++
		case "INFO":
		default:
			t.Fatalf("unexpected severity %q", level)
		}
	}
	if failures < 900 || failures > 1150 {
		t.Fatalf("error severity count = %d, want approximately 1024", failures)
	}
	for _, values := range []map[string]float64{{"warn": 0}, {"warning": 1}, {"warn": -1}} {
		if _, err := NewSeverities(values); err == nil {
			t.Fatalf("accepted invalid weights %v", values)
		}
	}
}
