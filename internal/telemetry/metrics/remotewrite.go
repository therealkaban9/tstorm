package metrics

import (
	"fmt"
	"math"
	"slices"

	"github.com/golang/snappy"
	"google.golang.org/protobuf/encoding/protowire"
)

// RemoteSample is one scalar sample with a Unix-millisecond timestamp.
type RemoteSample struct {
	TimestampMS int64
	Value       float64
}

// RemoteSeries caches the immutable label wire representation shared across
// batches for a physical time series. Samples are borrowed per Encode call.
type RemoteSeries struct {
	labelsWire []byte
	identity   string
	Samples    []RemoteSample
}

// NewRemoteSeries prepares the labels of a scalar physical series.
func NewRemoteSeries(series Series, samples []RemoteSample) (RemoteSeries, error) {
	if series.key == "" {
		return RemoteSeries{}, fmt.Errorf("uninitialized series")
	}
	if series.family.Kind != CounterKind && series.family.Kind != GaugeKind {
		return RemoteSeries{}, fmt.Errorf("remote write requires expanded physical series for composite metrics")
	}
	var labels []byte
	nameWritten := false
	for _, label := range series.labels {
		if label.Value == "" {
			return RemoteSeries{}, fmt.Errorf("remote write label %q requires a nonempty value", label.Name)
		}
		if !nameWritten && label.Name > "__name__" {
			labels = appendRemoteLabel(labels, "__name__", series.family.Name)
			nameWritten = true
		}
		labels = appendRemoteLabel(labels, label.Name, label.Value)
	}
	if !nameWritten {
		labels = appendRemoteLabel(labels, "__name__", series.family.Name)
	}
	return RemoteSeries{labelsWire: labels, identity: series.key, Samples: samples}, nil
}

func appendRemoteLabel(dst []byte, name, value string) []byte {
	size := 2 + protowire.SizeBytes(len(name)) + protowire.SizeBytes(len(value))
	dst = protowire.AppendTag(dst, 1, protowire.BytesType)
	dst = protowire.AppendVarint(dst, uint64(size))
	dst = protowire.AppendTag(dst, 1, protowire.BytesType)
	dst = protowire.AppendString(dst, name)
	dst = protowire.AppendTag(dst, 2, protowire.BytesType)
	return protowire.AppendString(dst, value)
}

// RemoteWriteEncoder writes the Remote Write 1.0 WriteRequest using protobuf
// wire primitives and Snappy block compression. Give each worker its own encoder.
type RemoteWriteEncoder struct {
	maxUncompressed int
	wire            []byte
	seen            map[string]struct{}
}

func NewRemoteWriteEncoder(maxUncompressed int) (*RemoteWriteEncoder, error) {
	if maxUncompressed <= 0 || snappy.MaxEncodedLen(maxUncompressed) < 0 {
		return nil, fmt.Errorf("invalid remote write request size")
	}
	return &RemoteWriteEncoder{maxUncompressed: maxUncompressed, seen: make(map[string]struct{})}, nil
}

func (e *RemoteWriteEncoder) Encode(dst []byte, batch []RemoteSeries) ([]byte, error) {
	e.wire = e.wire[:0]
	clear(e.seen)
	defer clear(e.seen)
	for _, series := range batch {
		if len(series.labelsWire) == 0 || len(series.Samples) == 0 {
			return dst, fmt.Errorf("remote write series requires labels and samples")
		}
		if _, ok := e.seen[series.identity]; ok {
			return dst, fmt.Errorf("remote write batch contains duplicate series")
		}
		e.seen[series.identity] = struct{}{}

		size := len(series.labelsWire)
		if size > e.maxUncompressed {
			return dst, fmt.Errorf("remote write label block exceeds configured byte limit")
		}
		for i, sample := range series.Samples {
			if i > 0 && sample.TimestampMS <= series.Samples[i-1].TimestampMS {
				return dst, fmt.Errorf("remote write samples must have increasing timestamps")
			}
			size += 1 + protowire.SizeBytes(remoteSampleSize(sample))
			if size > e.maxUncompressed {
				return dst, fmt.Errorf("remote write series exceeds configured byte limit")
			}
		}
		if 1+protowire.SizeBytes(size) > e.maxUncompressed-len(e.wire) {
			return dst, fmt.Errorf("remote write request exceeds configured byte limit")
		}
		e.wire = protowire.AppendTag(e.wire, 1, protowire.BytesType)
		e.wire = protowire.AppendVarint(e.wire, uint64(size))
		e.wire = append(e.wire, series.labelsWire...)
		for _, sample := range series.Samples {
			e.wire = appendRemoteSample(e.wire, sample)
		}
	}
	start := len(dst)
	dst = slices.Grow(dst, snappy.MaxEncodedLen(len(e.wire)))
	compressed := snappy.Encode(dst[start:cap(dst)], e.wire)
	return dst[:start+len(compressed)], nil
}

func remoteSampleSize(sample RemoteSample) int {
	return 10 + protowire.SizeVarint(uint64(sample.TimestampMS))
}

func appendRemoteSample(dst []byte, sample RemoteSample) []byte {
	dst = protowire.AppendTag(dst, 2, protowire.BytesType)
	dst = protowire.AppendVarint(dst, uint64(remoteSampleSize(sample)))
	dst = protowire.AppendTag(dst, 1, protowire.Fixed64Type)
	dst = protowire.AppendFixed64(dst, math.Float64bits(sample.Value))
	dst = protowire.AppendTag(dst, 2, protowire.VarintType)
	return protowire.AppendVarint(dst, uint64(sample.TimestampMS))
}
