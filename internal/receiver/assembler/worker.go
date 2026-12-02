package assembler

import (
	"context"
	"runtime/debug"
	"sdsyslog/internal/heartbeats"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"sdsyslog/internal/receiver/shard"
	"sdsyslog/pkg/protocol"
	"time"
)

func (manager *Manager) newWorker(shardInst *shard.Instance) (new *Instance) {
	new = &Instance{
		Shard:   shardInst,
		outbox:  manager.outQueue,
		Metrics: MetricStorage{},
	}
	return
}

func (instance *Instance) run() {
	ctx := instance.ctx

	for {
		// Stop this worker when cancel requested
		select {
		case <-ctx.Done():
			return
		default:
		}

		func() {
			// Record panics and continue defrag
			defer func() {
				if fatalError := recover(); fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx, "panic in assembler worker thread: %v\n%s", fatalError, stack)
				}
			}()

			bucketKey, ok := instance.Shard.PopKey(ctx)
			if !ok {
				if ctx.Err() == context.Canceled {
					// Normal exit procedure
					return
				}

				logctx.LogStdWarn(ctx, "failed to retrieve waiting bucket from shard-to-assembler queue\n")
				return
			}

			start := time.Now()
			bucket, notExist := instance.Shard.DrainBucket(ctx, bucketKey)
			if notExist {
				return
			}

			bucket.Mutex.RLock()
			var fragSlice []*protocol.Payload
			for _, fragment := range bucket.Fragments {
				fragSlice = append(fragSlice, fragment)
			}
			bucket.Mutex.RUnlock()

			// Record heartbeat stats - if message is a heartbeat itself, skipMessage is true (message should be effectively dropped)
			skipMessage := heartbeats.RecordReceivedHostState(&fragSlice)

			var finalMsg *protocol.Payload
			if !skipMessage {
				var err error
				finalMsg, err = protocol.Defragment(fragSlice)
				if err != nil {
					logctx.LogStdErr(ctx, "Failed assembly: %w\n", err)
					return
				}
			}

			// Record time metrics post-validation
			elapsedNs := uint64(time.Since(start).Nanoseconds()) //nolint:gosec // G115: duration is non-negative
			instance.Metrics.SumNs.Add(elapsedNs)
			for {
				currentMax := instance.Metrics.MaxNs.Load()
				if elapsedNs <= currentMax {
					break
				}
				if instance.Metrics.MaxNs.CompareAndSwap(currentMax, elapsedNs) {
					break
				}
			}

			if !skipMessage {
				// Push combined message to Stage 4 queue
				err := instance.outbox.PushWithRetry(finalMsg, parsing.ToUint64(finalMsg.Size()), 10)
				if err != nil {
					logctx.LogStdErr(ctx,
						"Failed to push message to output queue: host id %d, message id %d, hostname %s: %w\n",
						finalMsg.HostID, finalMsg.MsgID, finalMsg.Hostname, err)
					instance.Metrics.Dropped.Add(1)
					return
				}
			}

			instance.Metrics.ProcessedBuckets.Add(1) // increment success after push

			logctx.LogEvent(ctx, logctx.VerbosityData, logctx.InfoLog, "Processed bucket %v\n", bucketKey)
		}()
	}
}
