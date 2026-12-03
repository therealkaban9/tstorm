package engine

import (
	"context"
	"fmt"
	"time"
)

// Request describes a contiguous sequence of planned records at one scheduler timestamp.
type Request struct {
	Sequence  uint64
	Timestamp time.Time
	Count     int
}

// Generator produces one record. The caller passes Count equal to one.
type Generator[T any] interface {
	Generate(ctx context.Context, req Request) (T, error)
}

// BatchGenerator can append exactly req.Count records to dst in one call.
// With a zero-length dst, success returns a slice of length req.Count.
type BatchGenerator[T any] interface {
	GenerateBatch(ctx context.Context, dst []T, req Request) ([]T, error)
}

// Encoder appends the serialized batch to dst. It may read batch until it returns.
type Encoder[T any] interface {
	Encode(dst []byte, batch []T) ([]byte, error)
}

// Exporter borrows the batch for the duration of Export. Implementations that
// retain it beyond the call must take their own copy. Close runs after exports end.
type Exporter[T any] interface {
	Export(ctx context.Context, batch []T) (ExportResult, error)
	Close(ctx context.Context) error
}

// ExportResult accounts for records in the exporter's documented signal unit.
// Unknown includes transport success without a record-level acknowledgement.
// Bytes measures transmitted payload bytes, including partial sends when known.
type ExportResult struct {
	Accepted int
	Rejected int
	Unknown  int
	Bytes    int64
}

// GenerateBatch uses a generator's batch path when available. It returns an
// owned batch on success. A failure invalidates the batch and clears references.
func GenerateBatch[T any](ctx context.Context, generator Generator[T], dst []T, req Request) ([]T, error) {
	if req.Count < 0 || (req.Count > 0 && uint64(req.Count-1) > ^uint64(0)-req.Sequence) {
		return dst[:0], fmt.Errorf("invalid generation range: sequence=%d count=%d", req.Sequence, req.Count)
	}
	dst = dst[:0]
	if err := ctx.Err(); err != nil {
		return dst, err
	}
	if req.Count == 0 {
		return dst, nil
	}
	if batch, ok := generator.(BatchGenerator[T]); ok {
		out, err := batch.GenerateBatch(ctx, dst, req)
		if err != nil || len(out) != req.Count {
			clear(out)
			if err == nil {
				err = fmt.Errorf("batch generator produced %d records, expected %d", len(out), req.Count)
			}
			return out[:0], err
		}
		return out, nil
	}
	single := req
	single.Count = 1
	for i := 0; i < req.Count; i++ {
		if err := ctx.Err(); err != nil {
			clear(dst)
			return dst[:0], err
		}
		record, err := generator.Generate(ctx, single)
		if err != nil {
			clear(dst)
			return dst[:0], fmt.Errorf("generate sequence %d: %w", single.Sequence, err)
		}
		dst = append(dst, record)
		single.Sequence++
	}
	return dst, nil
}
