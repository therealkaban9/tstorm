package engine

import (
	"context"
	"fmt"
)

// EncodedSink borrows bytes until Send returns. count is the number of records
// in the adapter's documented signal unit.
type EncodedSink interface {
	Send(ctx context.Context, payload []byte, count int) (ExportResult, error)
	Close(ctx context.Context) error
}

// EncodedExporter adapts a typed encoder to a byte-oriented exporter.
// Give each export worker its own instance and give each instance a sink
// handle whose Close releases only the resources owned by that handle.
type EncodedExporter[T any] struct {
	encoder Encoder[T]
	sink    EncodedSink
	scratch []byte
	retain  int
}

// NewEncodedExporter takes ownership of a sink and limits retained scratch capacity.
func NewEncodedExporter[T any](encoder Encoder[T], sink EncodedSink, retain int) *EncodedExporter[T] {
	return &EncodedExporter[T]{encoder: encoder, sink: sink, retain: retain}
}

func (e *EncodedExporter[T]) Export(ctx context.Context, batch []T) (ExportResult, error) {
	if len(batch) == 0 {
		return ExportResult{}, nil
	}
	if err := ctx.Err(); err != nil {
		return ExportResult{}, err
	}
	payload, err := e.encoder.Encode(e.scratch[:0], batch)
	if cap(payload) <= e.retain {
		e.scratch = payload[:0]
	} else {
		e.scratch = nil
	}
	if err != nil {
		return ExportResult{}, fmt.Errorf("encode batch: %w", err)
	}
	return e.sink.Send(ctx, payload, len(batch))
}

func (e *EncodedExporter[T]) Close(ctx context.Context) error {
	e.scratch = nil
	return e.sink.Close(ctx)
}
