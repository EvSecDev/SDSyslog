package heartbeats

import (
	"fmt"
	"sdsyslog/pkg/protocol"
	"strings"
	"time"
)

// Checks a received heartbeat packet to ensure it is fully compliant.
// Caller must identify if the packet contains the ID field only.
func validateHeartbeat(packet *protocol.Payload) (err error) {
	enabledFlag, isHeartbeat := packet.CustomFields[CtxKeyID]
	if !isHeartbeat {
		// Caller passed regular packet, deny by drop
		err = fmt.Errorf("missing id field")
		return
	}

	if strings.HasPrefix(packet.Hostname, protocol.HostPrefixUnkSig) ||
		strings.HasPrefix(packet.Hostname, protocol.HostPrefixUnverified) {
		err = fmt.Errorf("unsigned/invalid/untrusted signature heartbeat packets are not permitted")
		return
	}

	enabled, ok := enabledFlag.(bool)
	if !ok {
		// Wrong type
		err = fmt.Errorf("id field value not of type boolean: %T", enabledFlag)
		return
	}
	if !enabled {
		// Placeholder must be set to true
		err = fmt.Errorf("id field value not set to true")
		return
	}

	intervalSecondsRaw, hasInterval := packet.CustomFields[CtxKeyIntervalSeconds]
	if !hasInterval {
		// Missing required field
		err = fmt.Errorf("interval field missing")
		return
	}
	intervalSeconds, ok := intervalSecondsRaw.(int64)
	if !ok {
		// Wrong type in field
		err = fmt.Errorf("interval field not of type int64: %T", intervalSecondsRaw)
		return
	}
	if intervalSeconds < 1 {
		// Out of bounds/uninitialized
		err = fmt.Errorf("interval field value is out of bounds (must be >0): %d", intervalSeconds)
		return
	}
	if intervalSeconds < 1 {
		// Out of bounds/uninitialized
		err = fmt.Errorf("interval field value is out of bounds (must be >0): %d", intervalSeconds)
		return
	}
	if (time.Duration(intervalSeconds) * time.Second) > MaxInterval {
		// Too high
		err = fmt.Errorf("interval field value seconds is out of bounds (must be <%.2f): %d", MaxInterval.Seconds(), intervalSeconds)
		return
	}

	rawSenderCount, hasCount := packet.CustomFields[CtxKeyPacketCount]
	if !hasCount {
		// Missing required field
		err = fmt.Errorf("missing packet count field")
		return
	}
	_, ok = rawSenderCount.(uint64)
	if !ok {
		// Wrong type
		err = fmt.Errorf("packet count field value not of type uint64: %T", rawSenderCount)
		return
	}
	// No value range check: 0 is valid.
	// The sender swaps its counter before the heartbeat itself is written to the socket.
	// The first heartbeat of an idle host legitimately carries a count of 0.

	if len(packet.Data) != 1 {
		err = fmt.Errorf("packet data payload is not exactly 1 byte: %d byte(s)", len(packet.Data))
		return
	}
	return
}
