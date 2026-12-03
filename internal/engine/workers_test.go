package engine

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestRunWorkersDrainsOnce(t *testing.T) {
	const entries = 32
	ctx := t.Context()
	q, err := NewQueue[int](entries, entries, Block)
	if err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		if _, err := q.Push(ctx, i, 1); err != nil {
			t.Fatal(err)
		}
	}
	q.Close()
	var visits [entries]atomic.Int64
	handlers := make([]Handler[int], 4)
	for i := range handlers {
		handlers[i] = func(_ context.Context, value int) error {
			visits[value].Add(1)
			return nil
		}
	}
	if err := RunWorkers(ctx, q, handlers); err != nil {
		t.Fatal(err)
	}
	for i := range visits {
		if count := visits[i].Load(); count != 1 {
			t.Errorf("entry %d handled %d times", i, count)
		}
	}
}

func TestRunWorkersFailure(t *testing.T) {
	ctx := t.Context()
	q, err := NewQueue[int](1, 1, Block)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Push(ctx, 1, 1); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("worker failure")
	handle := func(context.Context, int) error { return failure }
	if err := RunWorkers(ctx, q, []Handler[int]{handle, handle}); !errors.Is(err, failure) {
		t.Fatalf("worker error = %v", err)
	}
}

func BenchmarkFixedWorkers(b *testing.B) {
	for _, tc := range []struct {
		name  string
		count int
	}{{"one", 1}, {"four", 4}, {"sixteen", 16}} {
		b.Run(tc.name, func(b *testing.B) {
			ctx := b.Context()
			q, err := NewQueue[int](256, 256, Block)
			if err != nil {
				b.Fatal(err)
			}
			handlers := make([]Handler[int], tc.count)
			for i := range handlers {
				handlers[i] = func(context.Context, int) error { return nil }
			}
			done := make(chan error, 1)
			go func() { done <- RunWorkers(ctx, q, handlers) }()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := q.Push(ctx, 1, 1); err != nil {
					b.Fatal(err)
				}
			}
			q.Close()
			if err := <-done; err != nil {
				b.Fatal(err)
			}
			b.StopTimer()
		})
	}
}
