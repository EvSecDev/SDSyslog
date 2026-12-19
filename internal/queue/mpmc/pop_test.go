package mpmc

import (
	"context"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"testing"
	"time"
)

func TestQueueTryPop(t *testing.T) {
	queue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx := context.Background()

	_, success := queue.tryPop(ctx)
	if success {
		t.Fatalf("expected empty queue try-pop to fail")
	}

	err = queue.Push(42, 8)
	if err != nil {
		t.Fatalf("failed push: %v", err)
	}

	got, success := queue.tryPop(ctx)
	if !success {
		t.Fatalf("expected try-pop to return pushed value")
	}
	if got != 42 {
		t.Fatalf("want 42, got %d", got)
	}

	_, success = queue.tryPop(ctx)
	if success {
		t.Fatalf("expected drained queue try-pop to fail")
	}
}

func TestPopAny_QueueOrder(t *testing.T) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	err = firstQueue.Push(1, 8)
	if err != nil {
		t.Fatalf("failed push: %v", err)
	}
	err = secondQueue.Push(2, 8)
	if err != nil {
		t.Fatalf("failed push: %v", err)
	}

	ctx := context.Background()
	got, source, success := PopAny(ctx, firstQueue, secondQueue)
	if !success {
		t.Fatalf("expected PopAny to return an item")
	}
	if got != 1 || source != firstQueue {
		t.Fatalf("expected first queue's item, got %d", got)
	}

	got, source, success = PopAny(ctx, firstQueue, secondQueue)
	if !success {
		t.Fatalf("expected PopAny to return an item")
	}
	if got != 2 || source != secondQueue {
		t.Fatalf("expected second queue's item, got %d", got)
	}
}

func TestPopAny_BlocksUntilAnyQueueYields(t *testing.T) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx := t.Context()

	go func() {
		time.Sleep(20 * time.Millisecond)
		err := secondQueue.Push(7, 8)
		if err != nil {
			t.Errorf("failed push: %v", err)
		}
	}()

	got, source, success := PopAny(ctx, firstQueue, secondQueue)
	if !success {
		t.Fatalf("expected PopAny to return the pushed item")
	}
	if got != 7 || source != secondQueue {
		t.Fatalf("expected second queue's item, got %d", got)
	}
}

func TestPopAny_ContextCancel(t *testing.T) {
	firstQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}
	secondQueue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, source, success := PopAny(ctx, firstQueue, secondQueue)
	if success {
		t.Fatalf("expected cancellation to end the wait")
	}
	if source != nil {
		t.Fatalf("expected nil source queue on cancellation")
	}
}
