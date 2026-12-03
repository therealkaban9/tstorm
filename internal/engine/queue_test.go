package engine

import (
	"context"
	"errors"
	"testing"
)

func TestQueuePolicies(t *testing.T) {
	tests := []struct {
		policy    QueuePolicy
		want      Admission
		wantErr   error
		first     int
		remaining int
		bytes     int64
	}{
		{DropNewest, Admission{Dropped: 1, DroppedBytes: 7}, nil, 1, 2, 8},
		{DropOldest, Admission{Accepted: true, Dropped: 2, DroppedBytes: 8}, nil, 3, 1, 7},
		{Fail, Admission{}, ErrQueueFull, 1, 2, 8},
	}
	for _, tt := range tests {
		t.Run(string(tt.policy), func(t *testing.T) {
			ctx := t.Context()
			q, err := NewQueue[int](3, 10, tt.policy)
			if err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				if result, err := q.Push(ctx, i, 4); err != nil || !result.Accepted {
					t.Fatalf("seed item: %+v, %v", result, err)
				}
			}
			result, err := q.Push(ctx, 3, 7)
			if result != tt.want || !errors.Is(err, tt.wantErr) {
				t.Fatalf("push = %+v, %v; want %+v, %v", result, err, tt.want, tt.wantErr)
			}
			if items, bytes := q.Depth(); items != tt.remaining || bytes != tt.bytes {
				t.Fatalf("depth = %d, %d", items, bytes)
			}
			q.Close()
			if result, err := q.Push(ctx, 4, 1); !errors.Is(err, ErrQueueClosed) || result.Accepted {
				t.Fatalf("push to closed queue: %+v, %v", result, err)
			}
			for i := range tt.remaining {
				got, ok, err := q.Pop(ctx)
				if err != nil || !ok || got != tt.first+i {
					t.Fatalf("pop = %d, %t, %v", got, ok, err)
				}
			}
			if _, ok, err := q.Pop(ctx); ok || err != nil {
				t.Fatalf("pop after drain: %t, %v", ok, err)
			}
		})
	}
}

func TestQueueBlockedPush(t *testing.T) {
	ctx := t.Context()
	q, err := NewQueue[int](1, 10, Block)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.Push(ctx, 1, 5); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := q.Push(canceled, 2, 5)
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled push: %v", err)
	}

	go func() {
		_, err := q.Push(ctx, 3, 10)
		done <- err
	}()
	if got, ok, err := q.Pop(ctx); got != 1 || !ok || err != nil {
		t.Fatalf("pop = %d, %t, %v", got, ok, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, ok, err := q.Pop(ctx); got != 3 || !ok || err != nil {
		t.Fatalf("pop = %d, %t, %v", got, ok, err)
	}
	if _, err := q.Push(ctx, 4, 11); !errors.Is(err, ErrQueueWeight) {
		t.Fatalf("oversized item error = %v", err)
	}
}

func TestQueueCloseWakesEmptyReader(t *testing.T) {
	q, err := NewQueue[int](1, 1, Block)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, ok, err := q.Pop(t.Context())
		if ok {
			err = errors.New("unexpected item")
		}
		done <- err
	}()
	q.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func BenchmarkQueuePushPop(b *testing.B) {
	q, err := NewQueue[int](128, 128, Block)
	if err != nil {
		b.Fatal(err)
	}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := q.Push(ctx, 1, 1); err != nil {
			b.Fatal(err)
		}
		if _, ok, err := q.Pop(ctx); !ok || err != nil {
			b.Fatalf("pop: ok=%t, err=%v", ok, err)
		}
	}
}
