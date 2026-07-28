package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunAll_PreservesOrderOfResults(t *testing.T) {
	tasks := []Task[int]{
		func(ctx context.Context) int { return 1 },
		func(ctx context.Context) int { return 2 },
		func(ctx context.Context) int { return 3 },
	}
	got := RunAll(context.Background(), 2, tasks)
	want := []int{1, 2, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestRunAll_RespectsConcurrencyLimit(t *testing.T) {
	var current, maxSeen int32
	tasks := make([]Task[int], 10)
	for i := range tasks {
		tasks[i] = func(ctx context.Context) int {
			n := atomic.AddInt32(&current, 1)
			for {
				m := atomic.LoadInt32(&maxSeen)
				if n <= m || atomic.CompareAndSwapInt32(&maxSeen, m, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			atomic.AddInt32(&current, -1)
			return int(n)
		}
	}
	RunAll(context.Background(), 3, tasks)
	if maxSeen > 3 {
		t.Errorf("maxSeen concurrency = %d, want <= 3", maxSeen)
	}
}

func TestRunAll_EmptyTasksReturnsEmptySlice(t *testing.T) {
	got := RunAll[int](context.Background(), 2, nil)
	if len(got) != 0 {
		t.Errorf("len(got) = %d, want 0", len(got))
	}
}
