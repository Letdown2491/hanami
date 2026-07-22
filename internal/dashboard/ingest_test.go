package dashboard

import (
	"context"
	"testing"
	"time"
)

func TestIngestLimiterCapAndCancel(t *testing.T) {
	l := newIngestLimiter(2)
	ctx := context.Background()
	a1, a2 := l.acquire(ctx), l.acquire(ctx)
	if !a1 || !a2 {
		t.Fatal("the first two acquires should succeed")
	}
	// Saturated: an acquire on a canceled context gives up rather than blocking.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if l.acquire(cctx) {
		t.Error("acquire on a canceled context while saturated should return false")
	}
	// A release frees a slot for the next acquire.
	l.release()
	if !l.acquire(ctx) {
		t.Error("a slot should be available after release")
	}
}

func TestIngestLimiterBlocksUntilRelease(t *testing.T) {
	l := newIngestLimiter(1)
	if !l.acquire(context.Background()) {
		t.Fatal("first acquire should succeed")
	}
	got := make(chan bool, 1)
	go func() { got <- l.acquire(context.Background()) }()

	select {
	case <-got:
		t.Fatal("second acquire must block while the only slot is held")
	case <-time.After(50 * time.Millisecond):
	}

	l.release()
	select {
	case ok := <-got:
		if !ok {
			t.Error("acquire should succeed once a slot frees")
		}
	case <-time.After(time.Second):
		t.Error("acquire did not unblock after release")
	}
}

// A zero/negative cap falls back to the default rather than deadlocking at 0.
func TestIngestLimiterDefault(t *testing.T) {
	l := newIngestLimiter(0)
	for i := 0; i < 8; i++ {
		if !l.acquire(context.Background()) {
			t.Fatalf("default cap should allow 8 acquires, blocked at %d", i)
		}
	}
}
