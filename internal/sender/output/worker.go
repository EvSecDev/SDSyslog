package output

import (
	"runtime/debug"
	"sdsyslog/internal/atomics"
	"sdsyslog/internal/heartbeats"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/queue/mpmc"
)

func (manager *Manager) newWorker() (new *Instance) {
	if manager == nil {
		return
	}

	new = &Instance{
		inbox:         manager.InQueue,
		priorityInbox: manager.PriorityInQueue,
		conn:          manager.outDest,
		rateLimiter:   manager.rateLimiter,
		Metrics:       MetricStorage{},
	}
	return
}

func (instance *Instance) run() {
	if instance == nil {
		return
	}

	ctx := instance.ctx

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		func() {
			// Record panics and continue working
			defer func() {
				if fatalError := recover(); fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx,
						"panic in output worker thread: %v\n%s", fatalError, stack)
				}
			}()

			frag, source, ok := mpmc.PopAny(ctx, instance.priorityInbox, instance.inbox)
			if !ok {
				return
			}
			// Subtract data size from sum
			atomics.Subtract(&source.ActiveWrite.Load().Metrics.Bytes, uint64(len(frag)))

			// Pace standard queue writes with the shared token bucket
			if instance.rateLimiter != nil && source == instance.inbox {
				acquired, _, starved := instance.rateLimiter.Wait(ctx)
				if starved {
					instance.Metrics.RateLimited.Add(1)
				}
				if !acquired {
					return // Context cancelled mid-wait
				}
			}

			_, err := instance.conn.Write(frag)
			if err != nil {
				logctx.LogStdErr(ctx,
					"Failed to send fragment: %w\n", err)
				instance.Metrics.Dropped.Add(1)
				return
			}
			heartbeats.IncrementSent()

			pktLengthB := uint64(len(frag))
			instance.Metrics.SumPacketBytes.Add(pktLengthB)

			maxSeenPktBytes := instance.Metrics.MaxPacketBytes.Load()
			if pktLengthB > maxSeenPktBytes {
				instance.Metrics.MaxPacketBytes.CompareAndSwap(maxSeenPktBytes, pktLengthB)
			}

			instance.Metrics.TotalPackets.Add(1)

			logctx.LogEvent(ctx, logctx.VerbosityData, logctx.InfoLog,
				"Sent fragment (size %d) to %s\n", len(frag), instance.conn.RemoteAddr())
		}()
	}
}
