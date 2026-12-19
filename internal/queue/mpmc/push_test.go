package mpmc

import (
	"context"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"testing"
	"time"
)

func TestPushFailures(t *testing.T) {
	tests := []struct {
		name     string
		capacity uint64
		prefill  []int
		testPush int
		expectOK bool
	}{
		{"FullQueueFails", 4, []int{1, 2, 3, 4}, 5, false},
		{"RetryAfterSpace", 2, []int{1, 2}, 3, false}, // first fail
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue, err := New[int]([]string{logctx.NSTest}, tt.capacity, 2, global.DefaultMaxQueueSize)
			if err != nil {
				t.Fatalf("expected no error in creating queue, but got '%v'", err)
			}

			for _, value := range tt.prefill {
				err := queue.Push(value, 8)
				if err != nil {
					t.Fatalf("failed push: %v", err)
				}
			}

			err = queue.Push(tt.testPush, 8)
			if err != nil && tt.expectOK {
				t.Fatalf("expected ok=%v, got %v", tt.expectOK, err)
			}

			// Special case: retry test
			if tt.name == "RetryAfterSpace" {
				queue.Pop(context.Background())
				err := queue.Push(tt.testPush, 8)
				if err != nil {
					t.Fatalf("retry push should succeed: %v", err)
				}
			}
		})
	}
}

func TestNotEmptyChannel(t *testing.T) {
	queue, err := New[int]([]string{logctx.NSTest}, 8, 2, global.DefaultMaxQueueSize)
	if err != nil {
		t.Fatalf("expected no error in creating queue, but got '%v'", err)
	}

	// Test that the notEmpty channel works correctly
	go func() {
		for value := range 5 {
			err := queue.Push(value, 8)
			if err != nil {
				t.Errorf("Push failed for value %d: %v", value, err)
			}
		}
	}()

	// Now wait for the queue to have elements and ensure the channel is notified
	qPtr := queue.ActiveRead.Load()
	select {
	case <-qPtr.notEmpty:
		// Test passed, do nothing here
	case <-time.After(1 * time.Second):
		t.Errorf("Timeout waiting for notEmpty channel")
	}
}
