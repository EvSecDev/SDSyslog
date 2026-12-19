package mpmc

import (
	"context"
	"fmt"
	"runtime"
	"sdsyslog/internal/parsing"
	"time"
)

// Poll based wrapper around Push function to block until succeed (includes built-in poll interval)
func (container *Queue[T]) PushBlocking(ctx context.Context, value T, size int) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
			err := container.Push(value, parsing.ToUint64(size)) // try once
			if err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond) // or backoff
		}
	}
}

// Wrapper around Push function to retry push until succeed (includes build-in backoff timing - fixed length).
// Empty maxRetries will only attempt push once
func (container *Queue[T]) PushWithRetry(value T, size uint64, maxRetries int) (err error) {
	if maxRetries == 0 {
		maxRetries = 1
	}
	for range maxRetries {
		err = container.Push(value, size) // try once
		if err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond) // or backoff
	}
	return
}

// Attempts to write an element (non success = queue full)
func (container *Queue[T]) Push(value T, size uint64) (err error) {
	var queue *QueueInst[T]

	// Retry to get valid pointer
	for {
		queue = container.ActiveWrite.Load()
		if !queue.draining.Load() {
			break
		}
		// Loaded queue pointer is not valid to write to
		runtime.Gosched() // yield
	}

	queue.Metrics.PushAttempts.Add(1)

	var pos, seq uint64
	var cell *cell[T]

	for {
		pos = queue.tail.Load()
		cell = &queue.buf[pos&queue.mask.Load()]
		seq = cell.seq.Load()

		done := false
		switch {
		case seq == pos:
			if queue.tail.CompareAndSwap(pos, pos+1) {
				queue.Metrics.PushSuccess.Add(1)
				done = true
			} else {
				queue.Metrics.PushCASRetries.Add(1)
			}
		case seq < pos:
			queue.Metrics.PushSeqBehindTail.Add(1)
			err = fmt.Errorf("queue is full (size %d)", queue.Size)
			return
		default:
			queue.Metrics.PushStaleRetries.Add(1)
			runtime.Gosched() // yield then retry
		}
		if done {
			break
		}
	}

	cell.data = value
	cell.seq.Store(pos + 1)
	cell.size.Store(size)
	queue.Metrics.Depth.Add(1)
	queue.Metrics.Bytes.Add(size)

	// notify blocked consumers, non-blocking
	select {
	case queue.notEmpty <- struct{}{}:
	default:
	}

	return
}
