package mpmc

import (
	"context"
	"fmt"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"sync"
	"sync/atomic"
	"testing"
)

func TestQueueThroughput(t *testing.T) {
	queue, err := New[int]([]string{logctx.NSTest}, 16777216, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	// Simulate high throughput
	for value := range 10000000 {
		err := queue.Push(value, 8)
		if err != nil {
			t.Fatalf("Push failed for value %d: %v", value, err)
		}
	}

	for value := range 10000000 {
		_, success := queue.Pop(context.Background())
		if !success {
			t.Fatalf("Pop failed for index %d", value)
		}
	}
}

func BenchmarkQueue_Scaling(b *testing.B) {
	// If you are here to find why the overall test is slow, its not
	// Requires a few million iterations to get a stable per-op value (1-2 seconds per size on fast-ish consumer systems)

	sizes := []int{1024, 16384, 131072, 1048576}

	perOp := make([]float64, len(sizes))

	for idx, size := range sizes {
		queue, err := New[int]([]string{logctx.NSTest}, uint64(size*2), 2, global.DefaultMaxQueueSize)
		if err != nil {
			b.Fatalf("expected no error in creating queue, but got '%v'", err)
		}

		// Warm-up to stabilize caches, allocator, CPU frequency, etc.
		for i := range 1000 {
			err := queue.Push(i, 8)
			if err != nil {
				b.Fatalf("failed push: %v", err)
			}
			queue.Pop(context.Background())
		}

		b.Run(fmt.Sprintf("QueueCapacity=%d", size), func(b *testing.B) {
			for i := range b.N {
				err := queue.Push(i, 8)
				if err != nil {
					b.Fatalf("failed push: %v", err)
				}
				queue.Pop(context.Background())
			}
			perOp[idx] = float64(b.Elapsed().Nanoseconds()) / float64(b.N)
		})
	}

	// per-op time should be stable as we scale up
	for index := 1; index < len(perOp); index++ {
		if perOp[index] > perOp[index-1]*2.0 {
			b.Fatalf("scaling regression: per-op cost jumped %.2fx (%.2f - %.2f ns/op)",
				perOp[index]/perOp[index-1], perOp[index-1], perOp[index])
		}
	}
}

func BenchmarkQueue_PushAllocations(b *testing.B) {
	queue, err := New[int]([]string{logctx.NSTest}, 4, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	allocs := testing.AllocsPerRun(10000, func() {
		err := queue.Push(42, 8)
		if err != nil {
			b.Fatalf("failed push: %v", err)
		}
		queue.Pop(context.Background())
	})

	if allocs != 0 {
		b.Fatalf("Expected 0 allocations, got %f", allocs)
	}
}

func BenchmarkQueuePop_Baseline(b *testing.B) {
	queue, err := New[int]([]string{logctx.NSTest}, 64, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx := context.Background()

	for benchIteration := range b.N {
		err := queue.Push(benchIteration, 8)
		if err != nil {
			b.Fatalf("failed push: %v", err)
		}

		got, success := queue.Pop(ctx)
		if !success {
			b.Fatalf("pop failed on non-empty queue at iteration %d", benchIteration)
		}
		if got != benchIteration {
			b.Fatalf("want %d, got %d", benchIteration, got)
		}
	}
}

func BenchmarkPopAny_FastPath(b *testing.B) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 64, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 64, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx := context.Background()

	// Alternate the target queue to exercise cross-queue scanning
	for benchIteration := range b.N {
		targetQueue := firstQueue
		if benchIteration%2 == 1 {
			targetQueue = secondQueue
		}

		err := targetQueue.Push(benchIteration, 8)
		if err != nil {
			b.Fatalf("failed push: %v", err)
		}

		got, source, success := PopAny(ctx, firstQueue, secondQueue)
		if !success {
			b.Fatalf("PopAny failed on non-empty queue at iteration %d", benchIteration)
		}
		if source != targetQueue {
			b.Fatalf("wrong source queue at iteration %d", benchIteration)
		}
		if got != benchIteration {
			b.Fatalf("want %d, got %d at iteration %d", benchIteration, got, benchIteration)
		}
	}
}

func BenchmarkPopAny_ConcurrentConsumers(b *testing.B) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 1024, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 1024, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var consumedCount atomic.Int64
	var consumers sync.WaitGroup
	var producer sync.WaitGroup

	// Two consumers mirror the default output worker count
	const consumerCount = 2
	for range consumerCount {
		consumers.Go(func() {
			for {
				_, _, success := PopAny(ctx, firstQueue, secondQueue)
				if !success {
					return
				}
				consumedCount.Add(1)
			}
		})
	}

	// Producer pushes every item then cancels, letting consumers drain
	producer.Go(func() {
		for pushIteration := range b.N {
			targetQueue := firstQueue
			if pushIteration%2 == 1 {
				targetQueue = secondQueue
			}
			targetQueue.PushBlocking(ctx, pushIteration, 8)
		}
		cancel()
	})

	consumers.Wait()
	producer.Wait()

	if consumedCount.Load() != int64(b.N) {
		b.Fatalf("consumed %d items, expected %d", consumedCount.Load(), b.N)
	}
}

func BenchmarkPopAny_FastPathAllocations(b *testing.B) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		b.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx := context.Background()

	// Seed one item so every run has a deterministic fast-path pop
	err = firstQueue.Push(42, 8)
	if err != nil {
		b.Fatalf("failed push: %v", err)
	}

	allocs := testing.AllocsPerRun(10000, func() {
		err := firstQueue.Push(42, 8)
		if err != nil {
			b.Fatalf("failed push: %v", err)
		}

		got, source, success := PopAny(ctx, firstQueue, secondQueue)
		if !success {
			b.Fatalf("expected fast-path pop to succeed")
		}
		if got != 42 || source != firstQueue {
			b.Fatalf("expected firstQueue's item, got %d", got)
		}
	})

	if allocs != 0 {
		b.Fatalf("Expected 0 allocations, got %f", allocs)
	}
}
