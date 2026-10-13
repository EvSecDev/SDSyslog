package listener

import (
	"context"
	"errors"
	"net"
	"runtime/debug"
	"sdsyslog/internal/logctx"
	"sdsyslog/pkg/crypto/registry"
	"sdsyslog/pkg/protocol"
	"time"
)

func (manager *Manager) newWorker(conn *net.UDPConn) (new *Instance) {
	if manager == nil {
		return
	}

	new = &Instance{
		conn:         conn,
		outbox:       manager.outbox,
		minLen:       protocol.MinOuterPayloadLen,
		Metrics:      MetricStorage{},
		isReplayed:   manager.replayCache.isReplayed,
		ppsThreshold: manager.Config.PacketsPerSecondScale,
		ppsCalcBatch: manager.Config.PPSMeasureInterval,
		wakeScaler:   manager.wakeScaler,
		sleepScaler:  manager.sleepScaler,
	}
	return
}

const netipAddrSize = 24

func (instance *Instance) run() {
	if instance == nil {
		return
	}

	ctx := instance.ctx
	buffer := make([]byte, 65535)

	instance.ppsLastMeasureTime = time.Now()
	for {
		select {
		case <-ctx.Done():
			err := instance.conn.Close()
			if err != nil {
				logctx.LogStdErr(instance.ctx, "Failed to close socket: %w\n", err)
			}
			return
		default:
		}

		func() {
			defer func() {
				// Record panics and continue listening
				if fatalError := recover(); fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx, "panic in listener worker thread: %v\n%s", fatalError, stack)
				}
			}()

			// Blocking until data or connection is closed by manager
			endIndex, remoteAddr, err := instance.conn.ReadFromUDP(buffer)
			start := time.Now() // Record start time immediately after we read the packet
			if err != nil {
				if ctx.Err() != nil {
					// Cancellation received or worker shutdown set read deadline and then it exceeded.
					// Either way, move to context cancelled block.
					return
				}

				// If conn closed but ctx NOT canceled, return - treat as shutdown
				if errors.Is(err, net.ErrClosed) {
					// Stop ourselves - can't restart the closed connection.
					instance.cancel()
					return
				}

				// Otherwise, regular error
				logctx.LogStdErr(ctx, "Failed reading data from socket: %w\n", err)
				instance.Metrics.BusyNs.Add(uint64(time.Since(start))) //nolint:gosec // G115: duration is non-negative
				return
			}

			if endIndex == 0 {
				// Empty packets are always ignored
				return
			}

			payload := append([]byte(nil), buffer[:endIndex]...)
			instance.processPacket(ctx, remoteAddr, payload, start)
		}()
	}
}

func (instance *Instance) processPacket(ctx context.Context, remoteAddr *net.UDPAddr, payload []byte, readTime time.Time) {
	// Pre validation
	suiteInfo, validSuiteID := registry.GetSuiteInfo(payload[0])
	if len(payload) < instance.minLen || !validSuiteID {
		instance.Metrics.InvalidPackets.Add(1)
		instance.Metrics.BusyNs.Add(uint64(time.Since(readTime))) //nolint:gosec // G115: duration is non-negative
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.WarnLog,
			"Received invalid outer payload from %s (crypto id %d)\n", remoteAddr.String(), payload[0])
		return
	}

	// Replay attack protection - level 1
	//   minLen protects against packets smaller than key sizes
	pubKey := payload[registry.SuiteIDLen : registry.SuiteIDLen+suiteInfo.KeySize]
	if instance.isReplayed(pubKey) {
		instance.Metrics.InvalidPackets.Add(1)
		instance.Metrics.BusyNs.Add(uint64(time.Since(readTime))) //nolint:gosec // G115: duration is non-negative
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.WarnLog,
			"Received replayed outer payload from %s (crypto id %d)\n", remoteAddr.String(), payload[0])
		return
	}

	instance.checkScalingThresholds()

	var newQueueEntry Container
	newQueueEntry.Data = payload
	newQueueEntry.Meta.RemoteIP = remoteAddr.AddrPort().Addr()

	// Record time metrics post-validation
	elapsedNs := uint64(time.Since(readTime).Nanoseconds()) //nolint:gosec // G115: duration is non-negative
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

	size := len(newQueueEntry.Data) + netipAddrSize

	err := instance.outbox.Push(newQueueEntry, uint64(size))
	if err != nil {
		logctx.LogStdWarn(ctx, "failed to push packet from %q to processor queue: %w\n",
			remoteAddr.String(), err)
		instance.Metrics.Dropped.Add(1)
		return
	}
	instance.Metrics.ValidPackets.Add(1)                      // increment pkt count after push (success or not)
	instance.Metrics.BusyNs.Add(uint64(time.Since(readTime))) //nolint:gosec // G115: duration is non-negative
}

// Check scaling thresholds to send wake/sleep signals to scaler
func (instance *Instance) checkScalingThresholds() {
	instance.packetsSeen++
	if instance.packetsSeen < instance.ppsCalcBatch {
		// No calculations to be done yet.
		return
	}

	elapsed := time.Since(instance.ppsLastMeasureTime)
	pps := instance.packetsSeen * int(time.Second) / int(elapsed.Nanoseconds())

	// Reset counters
	instance.packetsSeen = 0
	instance.ppsLastMeasureTime = time.Now()

	if pps >= instance.ppsThreshold {
		if !instance.aboveThreshold {
			// First cross, wake scaler
			select {
			case instance.wakeScaler <- struct{}{}:
			default:
			}
			instance.Metrics.ScaleUpSignals.Add(1)
		}
		instance.aboveThreshold = true
	} else if instance.aboveThreshold {
		// No longer above threshold (fall through).
		// Reset and sleep scaler.
		instance.aboveThreshold = false
		select {
		case instance.sleepScaler <- struct{}{}:
		default:
		}
		instance.Metrics.ScaleDownSignals.Add(1)
	}
}
