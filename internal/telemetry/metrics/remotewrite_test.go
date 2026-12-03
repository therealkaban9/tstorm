package metrics

import (
	"bytes"
	"testing"

	"github.com/golang/snappy"
)

func TestRemoteWriteWire(t *testing.T) {
	series, err := NewSeries(Family{Name: "test_total", Kind: CounterKind}, nil)
	if err != nil {
		t.Fatal(err)
	}
	samples, err := NewRemoteSeries(series, []RemoteSample{{TimestampMS: 7, Value: 1}})
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := NewRemoteWriteEncoder(1024)
	if err != nil {
		t.Fatal(err)
	}
	prefix := []byte{0xa1, 0xb2}
	payload, err := encoder.Encode(prefix, []RemoteSeries{samples})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload[:2], prefix) {
		t.Fatal("encoder modified the caller's prefix")
	}
	wire, err := snappy.Decode(nil, payload[2:])
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("\x0a\x25\x0a\x16\x0a\x08__name__\x12\x0atest_total\x12\x0b\x09\x00\x00\x00\x00\x00\x00\xf0\x3f\x10\x07")
	if !bytes.Equal(wire, want) {
		t.Fatalf("wire=%x, want %x", wire, want)
	}
	samples.Samples = append(samples.Samples, RemoteSample{TimestampMS: 6, Value: 2})
	if _, err := encoder.Encode(nil, []RemoteSeries{samples}); err == nil {
		t.Fatal("out-of-order series accepted")
	}
}

func TestRemoteLabelsSorted(t *testing.T) {
	series, err := NewSeries(Family{Name: "test_gauge", Kind: GaugeKind},
		[]Label{{"z", "last"}, {"AZ", "first"}})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := NewRemoteSeries(series, []RemoteSample{{TimestampMS: 9, Value: 3}})
	if err != nil {
		t.Fatal(err)
	}
	first, name, last := bytes.Index(remote.labelsWire, []byte("AZ")),
		bytes.Index(remote.labelsWire, []byte("__name__")), bytes.Index(remote.labelsWire, []byte("last"))
	if !(first >= 0 && first < name && name < last) {
		t.Fatalf("labels not ordered: %q", remote.labelsWire)
	}
}

func BenchmarkRemoteWriteBlock(b *testing.B) {
	series, err := NewSeries(Family{Name: "requests_total", Kind: CounterKind}, []Label{{"service", "worker"}})
	if err != nil {
		b.Fatal(err)
	}
	samples := make([]RemoteSample, 100)
	for i := range samples {
		samples[i] = RemoteSample{TimestampMS: 1_786_000_000_000 + int64(i), Value: float64(i)}
	}
	remote, err := NewRemoteSeries(series, samples)
	if err != nil {
		b.Fatal(err)
	}
	batch := []RemoteSeries{remote}
	encoder, err := NewRemoteWriteEncoder(4 << 20)
	if err != nil {
		b.Fatal(err)
	}
	dst, err := encoder.Encode(nil, batch)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		dst, err = encoder.Encode(dst[:0], batch)
		if err != nil {
			b.Fatal(err)
		}
	}
}
