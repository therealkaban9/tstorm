package logs

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNDJSONRecord(t *testing.T) {
	r := Record{
		Timestamp: time.Date(2026, 12, 3, 10, 0, 0, 123, time.FixedZone("MSK", 3*3600)),
		Level:     "ERROR", Service: "example",
		Message: "line \"quoted\"\njava.lang.Example\n\tat 函数()",
		TraceID: "123", SpanID: "456",
	}
	got, err := AppendNDJSON(nil, r, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(got, []byte{'\n'}) != 1 || got[len(got)-1] != '\n' {
		t.Fatalf("not one NDJSON record: %q", got)
	}
	var fields map[string]string
	if err := json.Unmarshal(got, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["message"] != r.Message || fields["trace_id"] != "123" ||
		fields["span_id"] != "456" || fields["timestamp"] != "2026-12-03T07:00:00.000000123Z" {
		t.Fatalf("unexpected fields: %+v", fields)
	}

	prefix := []byte("first\n")
	got, err = AppendNDJSON(prefix, r, len(r.Message))
	if err == nil || !bytes.Equal(got, prefix) {
		t.Fatalf("oversized append mutated the batch: %q, err=%v", got, err)
	}
}

func FuzzJSONString(f *testing.F) {
	f.Add("first\nsecond\t\"quoted\"")
	f.Add(string([]byte{0xff, 0, '\n', '\\'}))
	f.Add("пример 🧪 &")
	f.Fuzz(func(t *testing.T, raw string) {
		encoded := appendJSONString(nil, raw)
		var got string
		if err := json.Unmarshal(encoded, &got); err != nil {
			t.Fatalf("invalid JSON encoding: %v", err)
		}
		canonical, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var want string
		if err := json.Unmarshal(canonical, &want); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("decoded string = %q, want %q", got, want)
		}
	})
}

func BenchmarkLogStrings(b *testing.B) {
	r := Record{
		Timestamp: time.Unix(1_786_000_000, 0),
		Level:     "INFO", Service: "checkout", Message: "order accepted",
	}
	prepared, err := (Plain{}).Format(nil, r)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("prepared", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(prepared)))
		dst := make([]byte, 0, len(prepared))
		for b.Loop() {
			dst = append(dst[:0], prepared...)
		}
	})
	b.Run("dynamic_plain", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(int64(len(prepared) + len(" id=") + 13))
		dst := make([]byte, 0, 256)
		id := uint64(1_000_000_000_000)
		for b.Loop() {
			dst, err = (Plain{}).Format(dst[:0], r)
			if err != nil {
				b.Fatal(err)
			}
			dst = AppendMessage(dst, "", id)
			id++
		}
	})
	for _, tc := range []struct {
		name, body string
	}{
		{"json", "received \"checkout\""},
		{"stacktrace", "unexpected error\n" + strings.Repeat("\tat checkout.execute(checkout.java:12)\n", 12)},
		{"utf8_16k", strings.Repeat("обработка🧪", 800)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			record := r
			record.Message = tc.body
			seed, err := AppendNDJSON(nil, record, 64<<10)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(seed)))
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				dst := make([]byte, 0, len(seed))
				for pb.Next() {
					next, err := AppendNDJSON(dst[:0], record, 64<<10)
					if err != nil {
						b.Error(err)
						return
					}
					dst = next
				}
			})
		})
	}
}

func BenchmarkStringConstruction(b *testing.B) {
	const prefix = "processed request for service=checkout"
	const start = uint64(1_000_000_000_000)
	const size = len(prefix) + len(" id=") + 13

	b.Run("append_bytes", func(b *testing.B) {
		b.SetBytes(int64(size))
		b.ReportAllocs()
		id := start
		dst := make([]byte, 0, size)
		for b.Loop() {
			dst = AppendMessage(dst[:0], prefix, id)
			id++
			runtime.KeepAlive(dst)
		}
	})
	b.Run("builder_string", func(b *testing.B) {
		b.SetBytes(int64(size))
		b.ReportAllocs()
		id := start
		var digits [20]byte
		for b.Loop() {
			var dst strings.Builder
			dst.Grow(size)
			dst.WriteString(prefix)
			dst.WriteString(" id=")
			dst.Write(strconv.AppendUint(digits[:0], id, 10))
			id++
			runtime.KeepAlive(dst.String())
		}
	})
}
