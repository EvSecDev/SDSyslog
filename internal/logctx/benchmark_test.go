package logctx

import (
	"context"
	"runtime"
	"testing"
)

func BenchmarkLogEvent_SingleProducer_Variables(b *testing.B) {
	ctx := context.Background()
	done := make(chan struct{})

	ctx = New(ctx, NSTest, 5, done)
	logger := GetLogger(ctx)

	if logger == nil {
		b.Fatal("logger is nil")
	}

	b.ReportAllocs()
	b.SetBytes(1)

	b.ResetTimer()
	for i := range b.N {
		LogStdInfo(ctx, "benchmark message %d", i)
	}
}

func BenchmarkLogEvent_ConstantMessage(b *testing.B) {
	ctx := context.Background()
	done := make(chan struct{})

	ctx = New(ctx, NSTest, 5, done)
	logger := GetLogger(ctx)

	if logger == nil {
		b.Fatal("logger is nil")
	}

	b.ReportAllocs()
	b.SetBytes(1)

	const maxQueue = 10_000
	for b.Loop() {
		LogStdInfo(ctx, "benchmark message")

		if len(logger.queue) > maxQueue {
			logger.mutex.Lock()
			logger.queue = logger.queue[len(logger.queue)-maxQueue:]
			logger.mutex.Unlock()
		}
	}
}

func BenchmarkLogEvent_MultiProducer(b *testing.B) {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)

	ctx := context.Background()
	done := make(chan struct{})

	ctx = New(ctx, NSTest, 5, done)
	logger := GetLogger(ctx)

	if logger == nil {
		b.Fatal("logger is nil")
	}

	b.ReportAllocs()
	b.SetBytes(1)
	b.SetParallelism(8)

	const maxQueue = 10_000

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		localCount := 0
		for pb.Next() {
			LogStdInfo(ctx, "parallel benchmark message")
			localCount++

			if localCount%256 == 0 {
				logger.mutex.Lock()
				if len(logger.queue) > maxQueue {
					// Drop oldest events
					logger.queue = logger.queue[len(logger.queue)-maxQueue:]
				}
				logger.mutex.Unlock()
			}
		}
	})
}
