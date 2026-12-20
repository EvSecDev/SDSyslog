package assembler

import (
	"maps"
	"runtime/debug"
	"sdsyslog/internal/atomics"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"sdsyslog/internal/queue/mpmc"
	"sdsyslog/pkg/protocol"
	"time"
)

func (manager *Manager) newWorker() (new *Instance) {
	if manager == nil {
		return
	}

	new = &Instance{
		inbox:                     manager.InQueue,
		priorityInbox:             manager.PriorityInQueue,
		outbox:                    manager.outQueue,
		priorityOutbox:            manager.priorityOutQueue,
		Metrics:                   MetricStorage{},
		hostID:                    manager.Config.HostID,
		maxPayloadSize:            manager.Config.MaxPayloadSize,
		cryptoSuiteID:             manager.Config.cryptoSuiteID,
		sigSuiteID:                manager.Config.sigSuiteID,
		throttlingEnabled:         manager.Config.ThrottlingEnabled,
		outputThrottlingThreshold: manager.Config.OutputThrottlingThreshold,
		outputThrottlingTime:      manager.Config.OutputThrottlingTime,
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
						"panic in assembler worker thread: %v\n%s", fatalError, stack)
				}
			}()

			container, source, ok := mpmc.PopAny(ctx, instance.priorityInbox, instance.inbox)
			if !ok {
				return
			}
			// Subtract data size from sum
			atomics.Subtract(&source.ActiveWrite.Load().Metrics.Bytes, parsing.ToUint64(container.Size()))

			// In-module added fields
			customFields := make(map[string]any)
			maps.Copy(customFields, container.Fields)

			newMsg := &protocol.Message{
				Timestamp: container.Timestamp,
				Hostname:  container.Hostname,
				Fields:    customFields,
				Data:      container.Data,
			}

			msgLengthB := uint64(len(newMsg.Data))

			instance.Metrics.TotalMessages.Add(1)
			instance.Metrics.TotalMsgSizeBytes.Add(msgLengthB)

			maxSeenMsgSizeBytes := instance.Metrics.MaxMsgSizeBytes.Load()
			if msgLengthB > maxSeenMsgSizeBytes {
				instance.Metrics.MaxMsgSizeBytes.CompareAndSwap(maxSeenMsgSizeBytes, msgLengthB)
			}

			packets, err := protocol.Create(newMsg,
				instance.hostID,
				instance.maxPayloadSize,
				instance.cryptoSuiteID,
				instance.sigSuiteID)
			if err != nil {
				logctx.LogStdErr(ctx, "failed serialization: %w\n", err)
				instance.Metrics.Dropped.Add(1)
				return
			}

			fragmentCount := uint64(len(packets))

			instance.Metrics.TotalFragmentCtn.Add(fragmentCount)

			maxSeenFragmentCount := instance.Metrics.MaxFragmentCtn.Load()
			if fragmentCount > maxSeenFragmentCount {
				instance.Metrics.MaxFragmentCtn.CompareAndSwap(maxSeenFragmentCount, fragmentCount)
			}

			totalPackets := len(packets)

			// Route fragments to the output queue matching the source lane
			targetOutbox := instance.outbox
			if source == instance.priorityInbox {
				targetOutbox = instance.priorityOutbox
			}

			for _, packet := range packets {
				targetOutbox.PushBlocking(ctx, packet, len(packet))

				// Throttle output rate with highly fragmented message
				if instance.throttlingEnabled && totalPackets > instance.outputThrottlingThreshold {
					time.Sleep(instance.outputThrottlingTime)
				}
			}
		}()
	}
}
