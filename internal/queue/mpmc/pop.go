package mpmc

import (
	"context"
	"runtime"
	"sdsyslog/internal/atomics"
	"sdsyslog/internal/logctx"
)

// Attempts to read an element. Returns false if empty.
func (container *Queue[T]) Pop(ctx context.Context) (out T, success bool) {
	var pos, seq uint64
	var cell *cell[T]

	for {
		queue := container.ActiveRead.Load()

		pos = queue.head.Load()
		cell = &queue.buf[pos&queue.mask.Load()]
		seq = cell.seq.Load()
		readySeq := pos + 1

		if seq == readySeq {
			queue.Metrics.PopAttempts.Add(1)
			if queue.head.CompareAndSwap(pos, pos+1) {
				out = container.finishPop(ctx, queue, pos, cell)
				success = true
				return
			}
			queue.Metrics.PopCASRetries.Add(1)
			continue
		}

		// queue empty: wait for signal or context cancel
		if seq < readySeq {
			queue.Metrics.PopEmptySeqBehind.Add(1)
			migrateSignal, ok := container.migrateCh.Load().(chan struct{})
			if !ok {
				logctx.LogStdErr(ctx,
					"failed to type assert migration channel to struct{}\n")
				return
			}

			select {
			case <-ctx.Done():
				success = false
				return
			case <-queue.notEmpty:
				continue // retry after being signaled
			case <-migrateSignal:
				// Finish migration by flipping read to write pointer
				// Woken via channel from another/this consumer (the one that reads the last queue item)
				container.ActiveRead.Store(container.ActiveWrite.Load())
				continue
			}
		}

		// seq > readySeq, another consumer ahead, retry
		queue.Metrics.PopStaleRetries.Add(1)
		runtime.Gosched()
	}
}

// PopAny blocks until either supplied queue has an item ready.
// Queues are scanned in order, so the first queue wins ties.
// Returns the winning queue alongside the value.
// Success is false only when ctx is cancelled before any item arrives.
func PopAny[T any](ctx context.Context, firstQueue, secondQueue *Queue[T]) (out T, source *Queue[T], success bool) {
	for {
		// Fast path: non-blocking pops in caller-supplied order
		var itemReady bool
		out, itemReady = firstQueue.tryPop(ctx)
		if itemReady {
			source = firstQueue
			success = true
			return
		}

		out, itemReady = secondQueue.tryPop(ctx)
		if itemReady {
			source = secondQueue
			success = true
			return
		}

		// Slow path: block until any queue or ctx signals
		firstMigrateSignal, firstMigrateOK := firstQueue.migrateCh.Load().(chan struct{})
		if !firstMigrateOK {
			firstMigrateSignal = make(chan struct{}) // never signaled; assertion failed
		}
		secondMigrateSignal, secondMigrateOK := secondQueue.migrateCh.Load().(chan struct{})
		if !secondMigrateOK {
			secondMigrateSignal = make(chan struct{}) // never signaled; assertion failed
		}

		select {
		case <-ctx.Done():
			return // context cancelled while waiting

		case <-firstQueue.ActiveRead.Load().notEmpty:
			// item pushed: rescan via fast path

		case <-secondQueue.ActiveRead.Load().notEmpty:
			// item pushed: rescan via fast path

		case <-firstMigrateSignal:
			// migration: flip this queue's read pointer, then rescan
			firstQueue.ActiveRead.Store(firstQueue.ActiveWrite.Load())

		case <-secondMigrateSignal:
			// migration: flip this queue's read pointer, then rescan
			secondQueue.ActiveRead.Store(secondQueue.ActiveWrite.Load())
		}
	}
}

// Attempts to read an element without waiting.
// Returns false when the queue is empty.
// Stale-sequence and CAS-loss cases retry internally (as in Pop).
func (container *Queue[T]) tryPop(ctx context.Context) (out T, success bool) {
	var pos, seq uint64
	var cell *cell[T]

	for {
		queue := container.ActiveRead.Load()

		pos = queue.head.Load()
		cell = &queue.buf[pos&queue.mask.Load()]
		seq = cell.seq.Load()
		readySeq := pos + 1

		if seq == readySeq {
			queue.Metrics.PopAttempts.Add(1)
			if queue.head.CompareAndSwap(pos, pos+1) {
				out = container.finishPop(ctx, queue, pos, cell)
				success = true
				return
			}
			queue.Metrics.PopCASRetries.Add(1)
			continue
		}

		if seq < readySeq {
			// queue empty: try-pop never waits
			queue.Metrics.PopEmptySeqBehind.Add(1)
			return
		}

		// seq > readySeq, another consumer ahead, retry
		queue.Metrics.PopStaleRetries.Add(1)
		runtime.Gosched()
	}
}

// Finishes a winning pop.
// Publishes the consumed cell, updates queue metrics, and wakes migration consumers on an emptied draining queue.
func (container *Queue[T]) finishPop(ctx context.Context, queue *QueueInst[T], pos uint64, cell *cell[T]) (out T) {
	out = cell.data
	cell.seq.Store(pos + queue.mask.Load() + 1)

	queue.Metrics.PopSuccess.Add(1)
	ok := atomics.Subtract(&queue.Metrics.Depth, 1)
	if !ok {
		logctx.LogStdWarn(ctx,
			"failed to decrement queue depth metric after successful pop\n")
	}
	ok = atomics.Subtract(&queue.Metrics.Bytes, cell.size.Swap(0))
	if !ok {
		logctx.LogStdWarn(ctx,
			"failed to decrement queue byte size metric after successful pop\n")
	}

	// Check for last pop on migrating queue (wake consumers)
	if queue.draining.Load() {
		if queue.head.Load() == queue.tail.Load() {
			migrateSignal, ok := container.migrateCh.Load().(chan struct{})
			if !ok {
				logctx.LogStdErr(ctx,
					"failed to type assert migration channel to struct{}\n")
				return
			}

			select {
			case migrateSignal <- struct{}{}:
			default: // channel full, skip (only need one signal)
			}
		}
	}
	return
}
