package exporter

import (
	"context"
	"fmt"
	"io"
	"os"

	"tstorm/internal/engine"
)

// Discard acknowledges records locally for no-network load generation tests.
type Discard struct{}

func (Discard) Send(ctx context.Context, payload []byte, count int) (engine.ExportResult, error) {
	if err := ctx.Err(); err != nil {
		return engine.ExportResult{}, err
	}
	return engine.ExportResult{Accepted: count}, nil
}

func (Discard) Close(context.Context) error { return nil }

// Writer writes an encoded batch synchronously. It owns the file opened via
// NewFile; NewWriter borrows its writer and never closes it.
type Writer struct {
	dst  io.Writer
	file *os.File
}

func NewWriter(dst io.Writer) *Writer { return &Writer{dst: dst} }

func NewFile(path string) (*Writer, error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open export file: %w", err)
	}
	return &Writer{dst: file, file: file}, nil
}

func (w *Writer) Send(ctx context.Context, payload []byte, count int) (engine.ExportResult, error) {
	if err := ctx.Err(); err != nil {
		return engine.ExportResult{}, err
	}
	n, err := w.dst.Write(payload)
	if err == nil && n != len(payload) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return engine.ExportResult{Unknown: count, Bytes: int64(n)}, fmt.Errorf("write export batch: %w", err)
	}
	return engine.ExportResult{Accepted: count, Bytes: int64(n)}, nil
}

func (w *Writer) Close(context.Context) error {
	if w.file == nil {
		return nil
	}
	file := w.file
	w.file = nil
	if err := file.Close(); err != nil {
		return fmt.Errorf("close export file: %w", err)
	}
	return nil
}
