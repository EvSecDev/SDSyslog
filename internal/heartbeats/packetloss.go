package heartbeats

import (
	"fmt"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"sdsyslog/pkg/protocol"
	"time"
)

// Records a validated heartbeat against the host's detection state:
// rolling-span loss evaluation, deadline tracking, and dead-alert backoff reset.
// Caller must hold host.stateLock.
//
// Loss is evaluated over the span of the K intervals ending at the previous heartbeat;
// during warm-up (fewer than K+1 ring entries) the span is shorter: ringSize-1 intervals.
// The current interval's packets may still be in flight, and the oldest ring entry
// provides the observation baseline rather than contributing to the expected count.
//
// The alert decision uses the inclusive observation (in-flight alone never raises an alert).
// The reported figure is a same-window snapshot at the previous heartbeat.
// Late arrivals after window end are not credited, so it can overstate current loss by up to one interval of in-flight traffic.
// Under the one-interval-lateness assumption the decision never over-reports.
func applyHeartbeat(track *receiverTracker, host *recvHostState, packet *protocol.Payload) {
	now := time.Now().UnixNano()
	previousHeartbeatAt := host.lastHeartbeatAt.Load()
	packetCount, _ := packet.CustomFields[CtxKeyPacketCount].(uint64) // Already type validated
	received := host.packetsReceived.Load()

	if host.hasPriorHeartbeat && host.lossRingSize >= 2 {
		oldest := host.lossRing[host.lossRingHead]
		newest := host.lossRing[(host.lossRingHead+host.lossRingSize-1)%lossRingCapacity]

		// Expected: every window entry except the oldest (baseline).
		expected := uint64(0)
		for i := 1; i < host.lossRingSize; i++ {
			expected += host.lossRing[(host.lossRingHead+i)%lossRingCapacity].count
		}

		if expected > 0 {
			// Decision window: everything received since the baseline up to now,
			// inclusive of the current interval's arrivals.
			observed := received - oldest.pkts
			lossPercent := (1 - float64(observed)/float64(expected)) * 100
			if lossPercent < 0 {
				lossPercent = 0
			}

			// Threshold semantics:
			//   0   = detection disabled
			//   1   = sentinel: alert on any single unaccounted packet
			//   > 1 = literal percent (alert when span loss reaches it)
			threshold := track.thresholds.PacketLossPercent
			var triggered bool
			switch {
			case threshold == 1:
				triggered = lossPercent > 0
			case threshold > 1:
				triggered = lossPercent >= threshold
			}
			if triggered {
				// Reporting window: same-window snapshot at the previous heartbeat.
				counted := newest.pkts - oldest.pkts
				var unaccounted uint64
				if expected > counted {
					unaccounted = expected - counted
				}
				// The now-inclusive remainder that triggered the alert
				// (guaranteed > 0 by the threshold check above).
				stillMissing := expected - observed
				windowLossPercent := (1 - float64(counted)/float64(expected)) * 100
				if windowLossPercent < 0 {
					windowLossPercent = 0
				}
				spanIntervals := host.lossRingSize - 1

				lossSummary := fmt.Sprintf("estimated %.2f%% loss over %d interval(s) [%s - %s]",
					windowLossPercent,
					spanIntervals,
					time.Unix(0, oldest.at).Format(time.RFC3339),
					time.Unix(0, newest.at).Format(time.RFC3339),
				)
				lossDetail := fmt.Sprintf("%d packet(s) reported, %d counted, %d unaccounted at window end, %d still unaccounted now\n",
					expected,
					counted,
					unaccounted,
					stillMissing,
				)
				logctx.LogStdWarn(track.ctx,
					"Packet loss from host %s: %s: %s\n",
					packet.Hostname,
					lossSummary,
					lossDetail,
				)
			}
		}
	}
	// Resolve any dead host alert with the arrival detail.
	logHeartbeatRecovery(track, host, previousHeartbeatAt, now, packet.Hostname)

	host.hasPriorHeartbeat = true
	host.lastHeartbeatAt.Store(now)
	host.countBase.Store(received)
	host.lastDeadAlertAt.Store(0) // Host is alive: stop dead host alert stream
	host.deadAlertMissed.Store(0)

	// The first entry inserted into an empty ring anchors the observation baseline.
	// Its sender count covers the interval before this receiver started counting for the host (pre-registration traffic),
	// which the observed window can never include - store zero so that interval is not charged to later spans.
	entryCount := packetCount
	if host.lossRingSize == 0 {
		entryCount = 0
	}
	host.lossRing[(host.lossRingHead+host.lossRingSize)%lossRingCapacity] = lossRingEntry{
		count: entryCount,
		pkts:  received,
		at:    now,
	}
	if host.lossRingSize < lossRingCapacity {
		host.lossRingSize++
	} else {
		host.lossRingHead = (host.lossRingHead + 1) % lossRingCapacity
	}
}

// Resolves a dead host alert against the arriving heartbeat.
// A late arrival is reported as lateness only (Info).
// Intervals missed entirely are reported as absorbed loss (Warn).
// Silent unless an alert fired during this gap: receiver restarts and on-time arrivals produce nothing.
func logHeartbeatRecovery(track *receiverTracker, host *recvHostState,
	previousHeartbeatAt int64, now int64, hostname string,
) {
	if previousHeartbeatAt == 0 {
		return
	}
	if host.lastDeadAlertAt.Load() == 0 {
		return
	}

	intervalSeconds := host.interval.Load()
	if intervalSeconds <= 0 {
		return
	}
	intervalNs := intervalSeconds * int64(time.Second)

	graceNs := int64(0)
	if track.packetDeadline != nil {
		graceNs = track.packetDeadline.Load()
	}

	gapNs := now - previousHeartbeatAt
	deadlineNs := intervalNs + graceNs
	if gapNs < deadlineNs {
		return
	}

	// Same missed-interval arithmetic as the dead host scanner.
	missedIntervals := (gapNs - graceNs) / intervalNs
	// This heartbeat fills one missed slot; the rest were lost.
	lostEntirely := missedIntervals - 1

	gapFormatted := parsing.TrimDurationPrecision(time.Duration(gapNs), 2)

	baseLog := fmt.Sprintf("Heartbeat recovery from %s", hostname)

	if lostEntirely <= 0 {
		overrunNs := gapNs - deadlineNs
		overrunFormatted := parsing.TrimDurationPrecision(time.Duration(overrunNs), 2)
		deadlineFormatted := parsing.TrimDurationPrecision(time.Duration(deadlineNs), 2)

		detail := fmt.Sprintf("arrived %s after the previous heartbeat (deadline %s, overrun %s)",
			gapFormatted, deadlineFormatted, overrunFormatted)
		logctx.LogStdInfo(track.ctx, "%s: %s. Late arrival only, no interval lost.\n",
			baseLog, detail)
		return
	}

	detail := fmt.Sprintf("arrived %s after the previous heartbeat. %d interval(s) lost entirely",
		gapFormatted, lostEntirely)
	logctx.LogStdWarn(track.ctx,
		"%s: %s. Packet loss for them is absorbed here and not reported.\n",
		baseLog, detail)
}
