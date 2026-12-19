package mpmc

import (
	"context"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"testing"
)

// Helper
func intPtr[T any](v T) *T { return new(v) }

func TestQueue_PushPopScenarios(t *testing.T) {
	type op struct {
		push *int // nil means pop
		want *int // nil means no expected output
	}

	tests := []struct {
		name     string
		capacity uint64
		ops      []op
	}{
		{
			name:     "SinglePushPop",
			capacity: 32,
			ops: []op{
				{push: intPtr(10)},
				{want: intPtr(10)},
			},
		},
		{
			name:     "SimpleWrap",
			capacity: 4,
			ops: []op{
				{push: intPtr(1)},
				{push: intPtr(2)},
				{push: intPtr(3)},
				{push: intPtr(4)},
				{want: intPtr(1)},
				{want: intPtr(2)},
			},
		},
		{
			name:     "DeepWrap",
			capacity: 4,
			ops: []op{
				{push: intPtr(0)},
				{push: intPtr(1)},
				{push: intPtr(2)},
				{push: intPtr(3)},
				{want: intPtr(0)},
				{want: intPtr(1)},
				{push: intPtr(100)}, // wrap happens here
				{push: intPtr(200)},
				{want: intPtr(2)},
				{want: intPtr(3)},
				{want: intPtr(100)},
				{want: intPtr(200)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue, err := New[int]([]string{logctx.NSTest}, tt.capacity, 2, global.DefaultMaxQueueSize)
			if err != nil {
				t.Fatalf("expected no error in creating queue, but got '%v'", err)
			}

			for iteration, op := range tt.ops {
				if op.push != nil {
					err := queue.Push(*op.push, 8)
					if err != nil {
						t.Fatalf("op %d: push(%d) failed", iteration, *op.push)
					}
				} else if op.want != nil {
					got, ok := queue.Pop(context.Background())
					if !ok {
						t.Fatalf("op %d: pop failed", iteration)
					}
					if got != *op.want {
						t.Fatalf("op %d: want %d, got %d", iteration, *op.want, got)
					}
				}
			}
		})
	}
}

func TestNewQueue_InvalidCapacity(t *testing.T) {
	tests := []struct {
		name     string
		capacity uint64
	}{
		{"Capacity3", 3},
		{"Capacity0", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New[int]([]string{logctx.NSTest}, tt.capacity, 2, global.DefaultMaxQueueSize)
			if err == nil {
				t.Fatalf("expected error in creating queue, but got nil")
			}
		})
	}
}
