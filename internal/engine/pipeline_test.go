package engine

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type sequenceGenerator struct {
	calls []Request
	fail  error
}

func (g *sequenceGenerator) Generate(_ context.Context, req Request) (uint64, error) {
	g.calls = append(g.calls, req)
	return req.Sequence, g.fail
}

type batchGenerator struct {
	sequenceGenerator
	delta int
}

func (g *batchGenerator) GenerateBatch(_ context.Context, dst []uint64, req Request) ([]uint64, error) {
	for i := 0; i < req.Count+g.delta; i++ {
		dst = append(dst, req.Sequence+uint64(i))
	}
	return dst, g.fail
}

func TestGenerateBatch(t *testing.T) {
	req := Request{Sequence: 4, Count: 3}
	t.Run("fallback", func(t *testing.T) {
		g := &sequenceGenerator{}
		got, err := GenerateBatch(t.Context(), g, make([]uint64, 0, 3), req)
		if err != nil || !slices.Equal(got, []uint64{4, 5, 6}) {
			t.Fatalf("batch = %v, %v", got, err)
		}
		for _, call := range g.calls {
			if call.Count != 1 {
				t.Fatalf("single generation got Count = %d", call.Count)
			}
		}
	})
	t.Run("batch fast path", func(t *testing.T) {
		g := &batchGenerator{}
		got, err := GenerateBatch(t.Context(), g, nil, req)
		if err != nil || !slices.Equal(got, []uint64{4, 5, 6}) || len(g.calls) != 0 {
			t.Fatalf("batch = %v, %v; Generate calls = %d", got, err, len(g.calls))
		}
	})
	t.Run("batch length mismatch", func(t *testing.T) {
		g := &batchGenerator{delta: -1}
		got, err := GenerateBatch(t.Context(), g, nil, req)
		if err == nil || len(got) != 0 {
			t.Fatalf("batch = %v, %v", got, err)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		g := &sequenceGenerator{}
		_, err := GenerateBatch(ctx, g, nil, req)
		if !errors.Is(err, context.Canceled) || len(g.calls) != 0 {
			t.Fatalf("error = %v; Generate calls = %d", err, len(g.calls))
		}
	})
}

type sequenceEncoder struct{ err error }

func (e sequenceEncoder) Encode(dst []byte, batch []uint64) ([]byte, error) {
	for _, value := range batch {
		dst = strconv.AppendUint(dst, value, 10)
		dst = append(dst, '\n')
	}
	return dst, e.err
}

type recordingSink struct {
	payload string
	count   int
	closed  bool
	sendErr error
}

func (s *recordingSink) Send(_ context.Context, payload []byte, count int) (ExportResult, error) {
	s.payload = string(payload)
	s.count = count
	return ExportResult{Unknown: count, Bytes: int64(len(payload))}, s.sendErr
}

func (s *recordingSink) Close(context.Context) error {
	s.closed = true
	return nil
}

func TestEncodedExporter(t *testing.T) {
	g := &sequenceGenerator{}
	batch, err := GenerateBatch(t.Context(), g, nil, Request{Sequence: 7, Count: 2})
	if err != nil {
		t.Fatal(err)
	}
	sink := &recordingSink{}
	exporter := NewEncodedExporter[uint64](sequenceEncoder{}, sink, 64)
	result, err := exporter.Export(t.Context(), batch)
	if err != nil || result.Unknown != 2 || result.Bytes != 4 || sink.payload != "7\n8\n" || sink.count != 2 {
		t.Fatalf("result = %+v, payload = %q, err = %v", result, sink.payload, err)
	}
	first := cap(exporter.scratch)
	sink.sendErr = errors.New("partial delivery")
	result, err = exporter.Export(t.Context(), []uint64{9})
	if !errors.Is(err, sink.sendErr) || result.Unknown != 1 || sink.payload != "9\n" || cap(exporter.scratch) != first {
		t.Fatalf("result = %+v, payload = %q, err = %v", result, sink.payload, err)
	}
	if err := exporter.Close(t.Context()); err != nil || !sink.closed || cap(exporter.scratch) != 0 {
		t.Fatalf("close: sink closed=%t, scratch capacity=%d, error=%v", sink.closed, cap(exporter.scratch), err)
	}
}

func TestEncodedExporterEncodingFailure(t *testing.T) {
	sink := &recordingSink{}
	encodeErr := errors.New("cannot encode")
	exporter := NewEncodedExporter[uint64](sequenceEncoder{err: encodeErr}, sink, 1)
	_, err := exporter.Export(t.Context(), []uint64{99})
	if !errors.Is(err, encodeErr) || !strings.Contains(err.Error(), "encode batch") || sink.count != 0 || exporter.scratch != nil {
		t.Fatalf("error = %v, sink count = %d, scratch = %v", err, sink.count, exporter.scratch)
	}
}
