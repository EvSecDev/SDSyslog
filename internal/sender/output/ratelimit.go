package output

import (
	"context"
	"math"
	"time"
)

// Creates a token bucket starting full (burst capacity).
func NewTokenBucket(packetsPerSecond, burstPackets int) (new *TokenBucket) {
	new = &TokenBucket{
		rate:   float64(packetsPerSecond),
		burst:  float64(burstPackets),
		tokens: float64(burstPackets),
		last:   time.Now(),
	}
	return
}

// Blocks until a token is available or ctx is cancelled.
// Returns whether a token was acquired, total time spent
// waiting, and whether the caller had to wait at all.
// On context cancellation the token is not consumed.
func (bucket *TokenBucket) Wait(ctx context.Context) (acquired bool, waited time.Duration, starved bool) {
	start := time.Now()

	for {
		bucket.mutex.Lock()
		now := time.Now()
		elapsed := now.Sub(bucket.last)
		bucket.last = now
		bucket.tokens = math.Min(bucket.burst, bucket.tokens+elapsed.Seconds()*bucket.rate)

		if bucket.tokens >= 1 {
			bucket.tokens--
			bucket.mutex.Unlock()

			acquired = true
			waited = time.Since(start)
			return
		}

		// No token yet: note starvation and wait for the next refill
		starved = true
		deficitSeconds := (1 - bucket.tokens) / bucket.rate
		bucket.mutex.Unlock()

		timer := time.NewTimer(time.Duration(deficitSeconds * float64(time.Second)))
		select {
		case <-ctx.Done():
			timer.Stop()
			waited = time.Since(start)
			return
		case <-timer.C:
			// Re-check under lock: another waiter may have taken the token
		}
	}
}
