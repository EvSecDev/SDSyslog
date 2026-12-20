package output

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestTokenBucket_BurstAcquire(t *testing.T) {
	bucket := NewTokenBucket(10, 5)

	ctx := context.Background()
	for burstIndex := range 5 {
		acquired, _, starved := bucket.Wait(ctx)
		if !acquired {
			t.Fatalf("expected burst token %d to acquire immediately", burstIndex)
		}
		if starved {
			t.Fatalf("expected burst token %d to acquire without waiting", burstIndex)
		}
	}
}

func TestTokenBucket_StarvedWait(t *testing.T) {
	bucket := NewTokenBucket(10, 2)

	ctx := context.Background()
	// Drain burst capacity
	for range 2 {
		bucket.Wait(ctx)
	}

	// Next token needs ~100ms of refill; at this rate jitter up to
	// ~90ms cannot manufacture one early or shorten the wait below 10ms
	acquired, waited, starved := bucket.Wait(ctx)
	if !acquired {
		t.Fatalf("expected refill to provide a token")
	}
	if !starved {
		t.Fatalf("expected refill wait to register as starved")
	}
	if waited < 10*time.Millisecond {
		t.Fatalf("expected measurable wait, got %v", waited)
	}
}

func TestTokenBucket_ContextCancel(t *testing.T) {
	bucket := NewTokenBucket(1, 1)

	// Drain the single token
	bucket.Wait(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	acquired, _, starved := bucket.Wait(ctx)
	if acquired {
		t.Fatalf("expected cancellation to end the wait")
	}
	if !starved {
		t.Fatalf("expected cancelled wait to register as starved")
	}
}

func TestTokenBucket_ConcurrentWaiters(t *testing.T) {
	bucket := NewTokenBucket(1000, 5)

	const waiterCount = 20
	acquiredFlags := make([]bool, waiterCount)

	var waitGroup sync.WaitGroup
	for waiterIndex := range waiterCount {
		waitGroup.Go(func() {
			acquired, _, _ := bucket.Wait(context.Background())
			acquiredFlags[waiterIndex] = acquired
		})
	}
	waitGroup.Wait()

	for waiterIndex, acquired := range acquiredFlags {
		if !acquired {
			t.Fatalf("waiter %d did not acquire a token", waiterIndex)
		}
	}
}

func TestTokenBucket_RefillCapsAtBurst(t *testing.T) {
	bucket := NewTokenBucket(30, 3)

	ctx := context.Background()
	// Drain burst capacity
	for range 3 {
		bucket.Wait(ctx)
	}

	// Idle 150ms: refill would mint 4.5 tokens, cap holds it at 3.
	// An uncapped bucket would hand out a 4th token immediately.
	time.Sleep(150 * time.Millisecond)

	for burstIndex := range 3 {
		acquired, _, starved := bucket.Wait(ctx)
		if !acquired {
			t.Fatalf("expected capped burst token %d to acquire", burstIndex)
		}
		if starved {
			t.Fatalf("expected capped burst token %d to acquire without waiting", burstIndex)
		}
	}

	// 4th token: capped bucket has ~0 left. A cancelled context ends
	// the wait immediately - no refill timer to race against.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()

	acquired, _, _ := bucket.Wait(cancelCtx)
	if acquired {
		t.Fatalf("expected wait past capped burst to starve")
	}
}
