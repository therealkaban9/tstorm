package engine

import (
	"errors"
	"testing"
)

func TestFanoutSlowTargetDoesNotBlockFastTarget(t *testing.T) {
	f, err := NewFanout[int](8, []FanoutTarget{
		{Name: "slow", Items: 1, Bytes: 4, Policy: DropNewest},
		{Name: "fast", Items: 1, Bytes: 4, Policy: Fail},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	results := f.Publish(ctx, 1, 4, nil)
	if !results[0].Admission.Accepted || !results[1].Admission.Accepted || f.ReservedBytes() != 8 {
		t.Fatalf("first deliveries=%+v bytes=%d", results, f.ReservedBytes())
	}

	fast, _ := f.Queue("fast")
	if value, ok, err := fast.Pop(ctx); err != nil || !ok || value != 1 {
		t.Fatalf("fast pop=%d, %t, %v", value, ok, err)
	}
	results = f.Publish(ctx, 2, 4, results[:0])
	if results[0].Admission != (Admission{Dropped: 1, DroppedBytes: 4}) ||
		!results[1].Admission.Accepted || f.ReservedBytes() != 8 {
		t.Fatalf("second deliveries=%+v bytes=%d", results, f.ReservedBytes())
	}
	f.Close()
	slow, _ := f.Queue("slow")
	for i, queue := range []*Queue[int]{slow, fast} {
		if value, ok, err := queue.Pop(ctx); err != nil || !ok || value != i+1 {
			t.Fatalf("drain pop=%d, %t, %v", value, ok, err)
		}
	}
	if bytes := f.ReservedBytes(); bytes != 0 {
		t.Fatalf("drained fan-out retains %d bytes", bytes)
	}
}

func TestFanoutGlobalBudgetAcrossEviction(t *testing.T) {
	f, err := NewFanout[int](12, []FanoutTarget{
		{Name: "rolling", Items: 1, Bytes: 12, Policy: DropOldest},
		{Name: "full", Items: 1, Bytes: 12, Policy: Fail},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	result := f.Publish(ctx, 1, 6, nil)
	if !result[0].Admission.Accepted || !result[1].Admission.Accepted {
		t.Fatalf("first deliveries=%+v", result)
	}
	result = f.Publish(ctx, 2, 8, result[:0])
	if !errors.Is(result[0].Err, ErrQueueBudget) || result[0].Admission.Dropped != 0 {
		t.Fatalf("failed reservation evicted existing work: %+v", result[0])
	}
	result = f.Publish(ctx, 3, 6, result[:0])
	if got := result[0].Admission; !got.Accepted || got.Dropped != 1 || got.DroppedBytes != 6 || f.ReservedBytes() != 12 {
		t.Fatalf("replacement=%+v bytes=%d", got, f.ReservedBytes())
	}
	f.Close()
	for _, name := range []string{"rolling", "full"} {
		q, _ := f.Queue(name)
		q.discard()
	}
	if f.ReservedBytes() != 0 {
		t.Fatalf("discard left %d bytes reserved", f.ReservedBytes())
	}
}
