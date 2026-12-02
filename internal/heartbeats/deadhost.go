package heartbeats

import (
	"context"
	"runtime/debug"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"time"
)

// Polling worker to check receive state hosts for missing heartbeats from each sender.
func deadHostDetector(ctx context.Context) {
	poll := time.NewTicker(deadHostPollInterval)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		}

		func() {
			// Record panics and continue working
			defer func() {
				fatalError := recover()
				if fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx,
						"panic in heartbeat dead host detector: %v\n%s", fatalError, stack)
				}
			}()
			scanForDeadHosts(ctx)
		}()
	}
}

// Scans all known hosts and reports any that are past their heartbeat deadline.
func scanForDeadHosts(ctx context.Context) {
	state := recvState.Load()
	if state == nil {
		return
	}
	missingIntervals := state.thresholds.MissingIntervals
	if missingIntervals < 1 {
		// Detection disabled
		return
	}

	now := time.Now().UnixNano()
	intervalOf := func(host *recvHostState) int64 {
		return int64(time.Duration(host.interval.Load()) * time.Second)
	}

	// RLock for the whole scan: no map mutation happens here
	state.hostMutex.RLock()
	defer state.hostMutex.RUnlock()

	for hostname, host := range state.hostsByName {
		lastHeartbeat := host.lastHeartbeatAt.Load()
		if lastHeartbeat == 0 {
			// Cannot occur (set at registration or load), skip
			continue
		}

		intervalNs := intervalOf(host)
		graceNs := state.packetDeadline.Load()
		deadline := lastHeartbeat + int64(missingIntervals)*intervalNs + graceNs
		if now < deadline {
			continue
		}

		missed := (now - lastHeartbeat - graceNs) / intervalNs
		lastAlert := host.lastDeadAlertAt.Load()
		lastMissed := host.deadAlertMissed.Load()
		if lastMissed > 0 && missed < 2*lastMissed && now-lastAlert < int64(maxDeadAlertGap) {
			// Backoff: not yet double the previous missed count, and not at the 24h cap
			continue
		}

		logctx.LogStdWarn(ctx,
			"Dead host detected: %s has not delivered a heartbeat for %s (last heartbeat: %s, %d interval(s) missing)\n",
			hostname,
			parsing.TrimDurationPrecision(time.Duration(now-lastHeartbeat), 2),
			time.Unix(0, lastHeartbeat).Format(time.RFC3339Nano),
			missed)

		host.lastDeadAlertAt.Store(now)
		host.deadAlertMissed.Store(missed)
	}
}
