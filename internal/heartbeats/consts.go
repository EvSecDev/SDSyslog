package heartbeats

import "time"

const (
	CtxKeyID              string = "__d3-heartbeat"
	CtxKeyIntervalSeconds string = "intervalSeconds"
	CtxKeyPacketCount     string = "packetCount"

	stateFileName     string = "recv-hosts.state"
	tombstoneFileName string = "recv-hosts.tombstone"

	stateFlushInterval   time.Duration = 5 * time.Minute
	MaxInterval          time.Duration = 12 * time.Hour
	maxDeadAlertGap                    = 24 * time.Hour
	lossWindowIntervals                = 4
	lossRingCapacity                   = lossWindowIntervals + 1 // span entries + 1 observation baseline entry
	deadHostPollInterval time.Duration = 1 * time.Second
)
