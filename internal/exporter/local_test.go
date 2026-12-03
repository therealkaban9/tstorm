package exporter

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestLocalSinks(t *testing.T) {
	ctx := t.Context()
	payload := []byte("first\nsecond\n")
	discard, err := (Discard{}).Send(ctx, payload, 2)
	if err != nil || discard.Accepted != 2 || discard.Bytes != 0 {
		t.Fatalf("discard = %+v, %v", discard, err)
	}
	var out bytes.Buffer
	written, err := NewWriter(&out).Send(ctx, payload, 2)
	if err != nil || written.Accepted != 2 || written.Bytes != int64(len(payload)) || !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("stdout writer = %+v, %v; bytes=%q", written, err, out.Bytes())
	}
	partial, err := NewWriter(shortWriter{}).Send(ctx, payload, 2)
	if !errors.Is(err, io.ErrShortWrite) || partial.Unknown != 2 || partial.Bytes != int64(len(payload)-1) {
		t.Fatalf("partial writer = %+v, %v", partial, err)
	}
	path := filepath.Join(t.TempDir(), "payload.log")
	for range 2 {
		file, err := NewFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.Send(ctx, payload, 2)
		if err := errors.Join(writeErr, file.Close(ctx)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bytes.Repeat(payload, 2)) {
		t.Fatalf("file payload = %q, err = %v", got, err)
	}
}
