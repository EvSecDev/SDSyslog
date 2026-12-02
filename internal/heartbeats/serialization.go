package heartbeats

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"sdsyslog/internal/logctx"
	"strconv"
	"strings"
	"time"
)

// Serializes current package-level state into raw bytes
func serializeState() (snapshot []byte) {
	state := recvState.Load()
	if state == nil {
		return
	}

	state.hostMutex.Lock()
	defer state.hostMutex.Unlock()

	if len(state.hostsByName) == 0 {
		return
	}

	var lines []string
	for hostname, state := range state.hostsByName {
		if state == nil {
			// Omit from this snapshot (mid-write)
			continue
		}
		state.stateLock.Lock()
		line := fmt.Sprintf("%s,%d,%d,%d",
			base64.StdEncoding.EncodeToString([]byte(hostname)),
			state.interval.Load(),
			state.lastHeartbeatAt.Load(),
			state.packetsReceived.Load()-state.countBase.Load(),
		)
		state.stateLock.Unlock()
		lines = append(lines, line)
	}
	snapshot = []byte(strings.Join(lines, "\n"))
	return
}

// Deserializes raw bytes into the current package-level state
func deserializeSavedState(ctx context.Context, snapshot []byte) {
	state := recvState.Load()
	if state == nil {
		return
	}

	lines := bytes.Split(snapshot, []byte("\n"))
	if len(lines) == 0 {
		return
	}

	foundState := make(map[string]*recvHostState)
	for _, line := range lines {
		if len(line) == 0 {
			continue
		}

		fields := bytes.Split(line, []byte(","))
		if len(fields) != 4 {
			continue
		}

		rawHost := fields[0]
		hostBytes, lerr := base64.StdEncoding.DecodeString(string(rawHost))
		if lerr != nil {
			continue
		}
		hostname := string(hostBytes)
		if hostname == "" {
			continue
		}

		rawInterval := fields[1]
		interval, lerr := strconv.ParseInt(string(rawInterval), 10, 64)
		if lerr != nil {
			continue
		}
		if interval < 1 {
			// Illegal
			continue
		}

		var lastSeen int64
		var windowCount uint64
		if len(fields) == 4 {
			lastSeen, lerr = strconv.ParseInt(string(fields[2]), 10, 64)
			if lerr != nil || lastSeen < 1 {
				continue
			}
			windowCount, lerr = strconv.ParseUint(string(fields[3]), 10, 64)
			if lerr != nil {
				continue
			}
		} else {
			// Legacy line: no recorded last heartbeat, use load time
			lastSeen = time.Now().UnixNano()
		}

		// Safety, warn only
		_, alreadyExists := foundState[hostname]
		if alreadyExists {
			logctx.LogStdWarn(ctx, "Duplicate hostname in heartbeat state file: %q\n",
				hostname)
			continue
		}

		hostState := &recvHostState{}
		hostState.cfgWriteOnce.Do(func() {
			hostState.enabled.Store(true)
			hostState.interval.Store(interval)
		})
		hostState.lastHeartbeatAt.Store(lastSeen)
		hostState.packetsReceived.Store(windowCount)
		hostState.hasPriorHeartbeat = true

		// Phantom baseline: anchors the loss window at the recorded last heartbeat.
		// Count is zero (the pre-restart interval is not charged to post-restart spans)
		// and pkts is zero (the rehydrated counter starts from the in-flight window count at that time).
		hostState.lossRing[0] = lossRingEntry{count: 0, pkts: 0, at: lastSeen}
		hostState.lossRingHead = 0
		hostState.lossRingSize = 1

		foundState[hostname] = hostState
	}
	if len(foundState) == 0 {
		// All malformed entries
		return
	}

	state.hostMutex.Lock()
	defer state.hostMutex.Unlock()
	if len(state.hostsByName) > 0 {
		// Never permit overwriting current state.
		// This is only meant for bootstrapping after process restart.
		return
	}
	state.hostsByName = foundState
}
