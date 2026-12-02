package heartbeats

import (
	"context"
	"sdsyslog/internal/queue/mpmc"
	"sdsyslog/pkg/protocol"
	"sync"
	"sync/atomic"
	"time"
)

type receiverTracker struct {
	ctx context.Context

	thresholds     AlertConfig
	stateDirectory string
	packetDeadline *atomic.Int64

	hostMutex   sync.RWMutex
	hostsByName map[string]*recvHostState
}

type AlertConfig struct {
	// 0   = do not alert (detection disabled).
	// 1   = sentinel: alert on any single unaccounted packet (not a literal 1%).
	// > 1 = literal percent: alert when span loss reaches that percent.
	// The "any single packet" trigger uses the now-inclusive (conservative)
	// observation, so it catches any loss the detector can confirm.
	PacketLossPercent float64

	// 0=Don't alert. Alert once this many contiguous intervals are missed.
	MissingIntervals int
}

type recvHostState struct {
	stateLock sync.RWMutex

	packetsReceived atomic.Uint64
	countBase       atomic.Uint64 // packetsReceived at the last heartbeat (flush base; 0 after load)
	lastHeartbeatAt atomic.Int64  // Unix epoch nanoseconds

	hasPriorHeartbeat bool // under stateLock: load=true, fresh registration=false, true after each heartbeat
	lossRing          [lossRingCapacity]lossRingEntry
	lossRingHead      int // under stateLock: oldest entry index
	lossRingSize      int // under stateLock: valid entries (0..lossRingCapacity)

	// Dead alert backoff (not persisted)
	lastDeadAlertAt atomic.Int64 // unix ns; 0 = never alerted
	deadAlertMissed atomic.Int64 // missed-interval count at last alert; 0 = never alerted

	// All fields below must use sync once.
	// Host state cannot be turned off after enable.
	cfgWriteOnce sync.Once
	enabled      atomic.Bool
	interval     atomic.Int64
}

type lossRingEntry struct {
	count uint64 // packet count reported by the heartbeat at this position
	pkts  uint64 // packetsReceived after processing that heartbeat
	at    int64  // unix ns processing time (receiver clock)
}

type senderTracker struct {
	counter atomic.Uint64

	assemblerInbox *mpmc.Queue[*protocol.Message]
	interval       time.Duration
}
