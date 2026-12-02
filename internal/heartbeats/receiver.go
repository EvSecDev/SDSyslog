package heartbeats

import (
	"sdsyslog/internal/logctx"
	"sdsyslog/pkg/protocol"
)

// Main entry point for processing packets and heartbeats.
// Returns true when fragment is a heartbeat itself indicating that the message itself should be dropped.
func RecordReceivedHostState(fragSlice *[]*protocol.Payload) (skipFurtherProcessing bool) {
	state := recvState.Load()
	if state == nil {
		return
	}

	// Safety guards
	if fragSlice == nil {
		return
	}
	realFrags := *fragSlice
	if len(realFrags) == 0 {
		return
	}
	if realFrags[0] == nil {
		return
	}
	packetCount := len(realFrags)

	// Heartbeat packet never gets fragmented, default to first packet.
	_, isHeartbeat := realFrags[0].CustomFields[CtxKeyID]
	if isHeartbeat {
		// Heartbeat packets never go further through the parent pipeline
		skipFurtherProcessing = true

		err := validateHeartbeat(realFrags[0])
		if err != nil {
			// Malformed, but heartbeats are never processed further anyways.
			logctx.LogStdWarn(state.ctx, "Received malformed heartbeat packet from %s (%s): %w\n",
				realFrags[0].Hostname, realFrags[0].RemoteIP, err)
			return
		}
	}

	hostState := checkAndInitHost(state, realFrags[0])
	if hostState == nil {
		// Host not yet initialized, don't start counting yet.
		return
	}

	// Host state either already exists, got initialized, or was created by something else, attempt to lock this host
	hostState.stateLock.Lock()
	defer hostState.stateLock.Unlock()

	// If we got here, we always count every inbound packet (including heartbeats)
	hostState.packetsReceived.Add(uint64(packetCount))

	if isHeartbeat {
		applyHeartbeat(state, hostState, realFrags[0])
	}
	return
}

// Handles initial host addition to state map.
func checkAndInitHost(state *receiverTracker, packet *protocol.Payload) (hostState *recvHostState) {
	_, isHeartbeat := packet.CustomFields[CtxKeyID]

	state.hostMutex.RLock()
	hostState, isKnown := state.hostsByName[packet.Hostname]
	state.hostMutex.RUnlock()

	// Host addition to the map only ever occurs when this is a heartbeat packet.
	if isHeartbeat && !isKnown {
		intervalSecondsRaw := packet.CustomFields[CtxKeyIntervalSeconds]
		intervalSeconds, _ := intervalSecondsRaw.(int64) // Already type validated above

		// Upgrade to full lock with *intention* to create the host
		state.hostMutex.Lock()

		// Recheck under full lock.
		// Gap between read lock and full lock could have something else create this host.
		hostState, isKnown = state.hostsByName[packet.Hostname]
		if !isKnown {
			// Host is still unknown; with full ownership, create it.

			// Only initialize a host once at only the first heartbeat.
			// State is never removed, so unknown never happens again.

			hostState = &recvHostState{}
			hostState.cfgWriteOnce.Do(func() {
				hostState.enabled.Store(true)
				hostState.interval.Store(intervalSeconds)
			})

			// Store back in main map
			state.hostsByName[packet.Hostname] = hostState
		}

		// Release, done with modifications/checking
		state.hostMutex.Unlock()
	}

	return
}
