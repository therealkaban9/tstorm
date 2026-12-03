package batch

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestBatchLimits(t *testing.T) {
	now := time.Unix(0, 0)
	ctx := t.Context()
	tests := []struct {
		name     string
		maxItems int
		maxBytes int64
		later    time.Duration
		first    []int
	}{
		{"items", 2, 10, 0, []int{1, 2}},
		{"bytes", 10, 5, 0, []int{1}},
		{"interval", 10, 10, time.Second, []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := New[int](tt.maxItems, tt.maxBytes, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			var batches [][]int
			flush := func(_ context.Context, records []int) error {
				batches = append(batches, slices.Clone(records))
				return nil
			}
			for i, at := range []time.Time{now, now.Add(tt.later)} {
				ok, err := b.Add(ctx, at, i+1, 3, flush)
				if err != nil || !ok {
					t.Fatalf("add = %t, %v", ok, err)
				}
			}
			if len(batches) != 1 || !slices.Equal(batches[0], tt.first) {
				t.Fatalf("flushed batches = %v, want first batch %v", batches, tt.first)
			}
			if err := b.Flush(ctx, flush); err != nil || !b.Deadline().IsZero() {
				t.Fatalf("flush = %v, deadline = %v", err, b.Deadline())
			}
		})
	}
}

func TestBatchFailureDoesNotReplay(t *testing.T) {
	ctx := t.Context()
	b, err := New[int](1, 4, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	writeErr := errors.New("partial delivery")
	calls := 0
	flush := func(_ context.Context, _ []int) error {
		calls++
		return writeErr
	}
	if ok, err := b.Add(ctx, time.Time{}, 1, 5, flush); ok || !errors.Is(err, ErrOversized) {
		t.Fatalf("oversized add = %t, %v", ok, err)
	}
	if ok, err := b.Add(ctx, time.Time{}, 1, 4, flush); !ok || !errors.Is(err, writeErr) {
		t.Fatalf("failed add = %t, %v", ok, err)
	}
	if err := b.Flush(ctx, flush); err != nil || calls != 1 {
		t.Fatalf("subsequent flush = %v, calls = %d", err, calls)
	}
}

func BenchmarkBatching(b *testing.B) {
	batcher, err := New[int](64, 4096, time.Second)
	if err != nil {
		b.Fatal(err)
	}
	ctx := b.Context()
	flush := func(context.Context, []int) error { return nil }
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := batcher.Add(ctx, now, 1, 64, flush); err != nil {
			b.Fatal(err)
		}
	}
}
