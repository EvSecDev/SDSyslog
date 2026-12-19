package heartbeats

import (
	"context"
	"sdsyslog/internal/logctx"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	eventWaitTimeout = 200 * time.Millisecond
	quietCheckPeriod = 50 * time.Millisecond
)

var pkgCtx context.Context

func TestApplyHeartbeat(t *testing.T) {
	tests := []struct {
		name            string
		threshold       float64
		hostname        string
		packetCount     uint64
		preReceived     uint64 // packetsReceived value before the call (as RecordReceivedHostState would leave it)
		preRing         []lossRingEntry
		preRingHead     int
		preRingSize     int
		preHasPrior     bool
		preCountBase    uint64
		preAlertAt      int64
		preAlertMissed  int64
		expectAlert     bool
		postRingSize    int
		postRingHead    int
		postCountBase   uint64
		postAlertAt     int64 // expected lastDeadAlertAt after the call
		postAlertMissed int64
	}{
		{
			name:          "ingested host first heartbeat not evaluated",
			threshold:     5,
			hostname:      "host-ingested",
			packetCount:   40,
			preReceived:   37,                                   // windowCount 34 + 2 late span arrivals + this heartbeat
			preRing:       []lossRingEntry{{count: 0, pkts: 0}}, // phantom baseline from deserializeSavedState
			preRingSize:   1,
			preHasPrior:   true,
			expectAlert:   false, // ring size 1: the rehydrated span evaluates at the next heartbeat
			postRingSize:  2,
			postCountBase: 37,
		},
		{
			name:          "ingested host second heartbeat evaluates rehydrated interval",
			threshold:     5,
			hostname:      "host-ingested-2",
			packetCount:   21, // 20 data + previous heartbeat write, still in flight at evaluation
			preReceived:   38, // 37 + this heartbeat; no further span arrivals (4 of 40 lost)
			preRing:       []lossRingEntry{{count: 0, pkts: 0}, {count: 40, pkts: 37}},
			preRingSize:   2,
			preHasPrior:   true,
			preCountBase:  37,
			expectAlert:   true, // expected 40, observed 38, loss 5%
			postRingSize:  3,
			postCountBase: 38,
		},
		{
			name:          "growing span first evaluation",
			threshold:     10,
			hostname:      "host-growing",
			packetCount:   1,  // quiet interval: previous heartbeat write only
			preReceived:   15, // 14 + this heartbeat; 8 of 19 span data packets lost
			preRing:       []lossRingEntry{{count: 0, pkts: 1}, {count: 20, pkts: 14}},
			preRingSize:   2,
			preHasPrior:   true,
			preCountBase:  14,
			expectAlert:   true, // expected 20, observed 14, loss 30%
			postRingSize:  3,
			postCountBase: 15,
		},
		{
			name:        "sliding span evicts oldest entry",
			threshold:   5,
			hostname:    "host-sliding",
			packetCount: 100,
			preReceived: 2300,
			preRing: []lossRingEntry{
				{count: 300, pkts: 1500}, // idx0
				{count: 400, pkts: 1900}, // idx1
				{count: 100, pkts: 1000}, // idx2 (oldest, head)
				{count: 200, pkts: 1200}, // idx3
				{count: 500, pkts: 2300}, // idx4 (newest)
			},
			preRingHead:   2,
			preRingSize:   5,
			preHasPrior:   true,
			preCountBase:  2300,
			expectAlert:   true, // expected 1400, observed 1300, loss 7.14%
			postRingSize:  5,
			postRingHead:  3,
			postCountBase: 2300,
		},
		{
			name:          "zero expected count skips evaluation",
			threshold:     1,
			hostname:      "host-idle",
			packetCount:   0,
			preReceived:   10,
			preRing:       []lossRingEntry{{count: 0, pkts: 0}, {count: 0, pkts: 10}}, // idle host: no data packets
			preRingSize:   2,
			preHasPrior:   true,
			preCountBase:  10,
			expectAlert:   false,
			postRingSize:  3,
			postCountBase: 10,
		},
		{
			name:          "over-arrival clamps without alert",
			threshold:     1,
			hostname:      "host-duplicates",
			packetCount:   1,
			preReceived:   22, // 21 + this heartbeat
			preRing:       []lossRingEntry{{count: 0, pkts: 0}, {count: 20, pkts: 21}},
			preRingSize:   2,
			preHasPrior:   true,
			preCountBase:  21,
			expectAlert:   false, // observed 22 > expected 20, clamps to 0
			postRingSize:  3,
			postCountBase: 22,
		},
		{
			name:            "heartbeat resets dead alert backoff",
			threshold:       90,
			hostname:        "host-backoff-reset",
			packetCount:     2,
			preReceived:     23, // 21 + 2 data + this heartbeat
			preRing:         []lossRingEntry{{count: 0, pkts: 0}, {count: 20, pkts: 21}},
			preRingSize:     2,
			preHasPrior:     true,
			preCountBase:    21,
			preAlertAt:      12345,
			preAlertMissed:  7,
			expectAlert:     false, // expected 20, observed 23, clamps to 0
			postRingSize:    3,
			postCountBase:   23,
			postAlertAt:     0,
			postAlertMissed: 0,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			events := setupLogCapture(t)

			track := &receiverTracker{
				ctx:            pkgCtx,
				thresholds:     AlertConfig{PacketLossPercent: test.threshold},
				stateDirectory: t.TempDir(),
			}
			host := &recvHostState{
				hasPriorHeartbeat: test.preHasPrior,
				lossRingHead:      test.preRingHead,
				lossRingSize:      test.preRingSize,
			}
			copy(host.lossRing[:], test.preRing)
			host.packetsReceived.Store(test.preReceived)
			host.countBase.Store(test.preCountBase)
			host.lastDeadAlertAt.Store(test.preAlertAt)
			host.deadAlertMissed.Store(test.preAlertMissed)

			applyHeartbeat(track, host, testPacket(test.hostname, test.packetCount))

			if test.expectAlert {
				captured := waitForEvents(t, events, 1)
				if !strings.Contains(captured[0].Message, "Packet loss") ||
					!strings.Contains(captured[0].Message, test.hostname) {
					t.Fatalf("unexpected alert message: %s", captured[0].Message)
				}
			} else {
				assertNoEvents(t, events)
			}

			if host.lossRingSize != test.postRingSize {
				t.Errorf("ring size = %d, want %d", host.lossRingSize, test.postRingSize)
			}
			if host.lossRingHead != test.postRingHead {
				t.Errorf("ring head = %d, want %d", host.lossRingHead, test.postRingHead)
			}
			if host.countBase.Load() != test.postCountBase {
				t.Errorf("countBase = %d, want %d", host.countBase.Load(), test.postCountBase)
			}
			if !host.hasPriorHeartbeat {
				t.Error("hasPriorHeartbeat = false, want true")
			}
			if host.lastHeartbeatAt.Load() == 0 {
				t.Error("lastHeartbeatAt not set")
			}
			if host.lastDeadAlertAt.Load() != test.postAlertAt {
				t.Errorf("lastDeadAlertAt = %d, want %d", host.lastDeadAlertAt.Load(), test.postAlertAt)
			}
			if host.deadAlertMissed.Load() != test.postAlertMissed {
				t.Errorf("deadAlertMissed = %d, want %d", host.deadAlertMissed.Load(), test.postAlertMissed)
			}
		})
	}
}

// Verifies the sliding span's post-eviction ring contents explicitly.
func TestApplyHeartbeat_RingEvictionContents(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events) // drain guard: any alert here is a test bug

	track := &receiverTracker{
		thresholds:     AlertConfig{PacketLossPercent: 50}, // high: suppress alerts, focus on ring state
		stateDirectory: t.TempDir(),
	}
	host := &recvHostState{
		hasPriorHeartbeat: true,
		lossRingHead:      2,
		lossRingSize:      5,
	}
	host.lossRing[0] = lossRingEntry{count: 300, pkts: 1500}
	host.lossRing[1] = lossRingEntry{count: 400, pkts: 1900}
	host.lossRing[2] = lossRingEntry{count: 100, pkts: 1000}
	host.lossRing[3] = lossRingEntry{count: 200, pkts: 1200}
	host.lossRing[4] = lossRingEntry{count: 500, pkts: 2300}
	host.packetsReceived.Store(2300)
	host.countBase.Store(2300)

	applyHeartbeat(track, host, testPacket("host-eviction", 100))

	wantOrder := []lossRingEntry{
		{count: 200, pkts: 1200}, // idx3 - oldest
		{count: 500, pkts: 2300}, // idx4
		{count: 300, pkts: 1500}, // idx0
		{count: 400, pkts: 1900}, // idx1
		{count: 100, pkts: 2300}, // idx2 - newest, evicted the 100/1000 entry
	}
	for i, want := range wantOrder {
		got := host.lossRing[(host.lossRingHead+i)%lossRingCapacity]
		if got.count != want.count || got.pkts != want.pkts {
			t.Errorf("ring position %d = {count: %d, p: %d}, want {count: %d, p: %d}",
				i, got.count, got.pkts, want.count, want.pkts)
		}
	}
}

func TestScanForDeadHosts(t *testing.T) {
	const (
		interval         = 60 * time.Second
		missingIntervals = 2
		grace            = 200 * time.Millisecond
		margin           = 50 * time.Millisecond
	)

	newDeadHost := func(offset time.Duration) *recvHostState {
		host := &recvHostState{}
		host.interval.Store(int64(interval / time.Second))
		host.lastHeartbeatAt.Store(time.Now().Add(-offset).UnixNano())
		return host
	}

	tests := []struct {
		name             string
		missingIntervals int
		hostOffset       time.Duration // how long ago the last heartbeat was
		preAlertAtAgo    time.Duration // 0 = never alerted
		preAlertMissed   int64
		expectAlert      bool
		expectedMissed   int64
	}{
		{
			name:             "first alert at deadline",
			missingIntervals: missingIntervals,
			hostOffset:       2*interval + grace + margin,
			expectAlert:      true,
			expectedMissed:   2,
		},
		{
			name:             "no alert before deadline",
			missingIntervals: missingIntervals,
			hostOffset:       2*interval + grace - margin,
			expectAlert:      false,
		},
		{
			name:             "backoff suppresses below double previous",
			missingIntervals: missingIntervals,
			hostOffset:       3*interval + grace + margin,
			preAlertAtAgo:    time.Hour,
			preAlertMissed:   2,
			expectAlert:      false, // missed 3 < 2*2
		},
		{
			name:             "backoff alerts at double previous",
			missingIntervals: missingIntervals,
			hostOffset:       4*interval + grace + margin,
			preAlertAtAgo:    time.Hour,
			preAlertMissed:   2,
			expectAlert:      true,
			expectedMissed:   4,
		},
		{
			name:             "backoff continues doubling",
			missingIntervals: missingIntervals,
			hostOffset:       8*interval + grace + margin,
			preAlertAtAgo:    time.Hour,
			preAlertMissed:   4,
			expectAlert:      true,
			expectedMissed:   8,
		},
		{
			name:             "24h cap overrides backoff",
			missingIntervals: missingIntervals,
			hostOffset:       5*interval + grace + margin,
			preAlertAtAgo:    24*time.Hour + time.Second,
			preAlertMissed:   4,
			expectAlert:      true, // missed 5 < 2*4, but cap elapsed
			expectedMissed:   5,
		},
		{
			name:             "detection disabled with missing intervals zero",
			missingIntervals: 0,
			hostOffset:       100 * interval,
			expectAlert:      false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			events := setupLogCapture(t)

			deadline := &atomic.Int64{}
			deadline.Store(int64(grace))
			host := newDeadHost(test.hostOffset)
			if test.preAlertAtAgo > 0 {
				host.lastDeadAlertAt.Store(time.Now().Add(-test.preAlertAtAgo).UnixNano())
				host.deadAlertMissed.Store(test.preAlertMissed)
			}

			track := &receiverTracker{
				thresholds:     AlertConfig{MissingIntervals: test.missingIntervals},
				stateDirectory: t.TempDir(),
				packetDeadline: deadline,
				hostsByName:    map[string]*recvHostState{"host-dead-test": host},
			}
			recvState.Store(track)
			t.Cleanup(func() { recvState.Store(nil) })

			scanForDeadHosts(pkgCtx)

			if test.expectAlert {
				captured := waitForEvents(t, events, 1)
				if !strings.Contains(captured[0].Message, "Dead host") ||
					!strings.Contains(captured[0].Message, "host-dead-test") {
					t.Fatalf("unexpected alert message: %s", captured[0].Message)
				}
				if host.deadAlertMissed.Load() != test.expectedMissed {
					t.Errorf("deadAlertMissed = %d, want %d", host.deadAlertMissed.Load(), test.expectedMissed)
				}
				if host.lastDeadAlertAt.Load() == 0 {
					t.Error("lastDeadAlertAt not updated")
				}
			} else {
				assertNoEvents(t, events)
				if host.deadAlertMissed.Load() != test.preAlertMissed {
					t.Errorf("deadAlertMissed changed to %d, want %d", host.deadAlertMissed.Load(), test.preAlertMissed)
				}
			}
		})
	}
}

func TestScanForDeadHosts_NilState(t *testing.T) {
	events := setupLogCapture(t)
	recvState.Store(nil)

	scanForDeadHosts(pkgCtx) // must not panic

	assertNoEvents(t, events)
}

func TestApplyHeartbeat_RegistrationGap(t *testing.T) {
	events := setupLogCapture(t)

	track := &receiverTracker{
		ctx:            pkgCtx,
		thresholds:     AlertConfig{PacketLossPercent: 1},
		stateDirectory: t.TempDir(),
	}
	host := &recvHostState{}
	// H1 heartbeat itself
	// The 100 pre-registration data packets were received but not counted (host unregistered at that time).
	host.packetsReceived.Store(1)

	// H1: registration heartbeat, no evaluation (first heartbeat, empty ring anchors the baseline).
	applyHeartbeat(track, host, testPacket("host-reg", 100))
	assertNoEvents(t, events)

	// H2: no actual loss in this interval (20 data + H1 write).
	// Ring size 1 at evaluation: no span to measure yet.
	host.packetsReceived.Store(22) // 1 + 20 data + H2
	applyHeartbeat(track, host, testPacket("host-reg", 21))
	assertNoEvents(t, events)

	// H3: first evaluation, span (t1, t2].
	// The zeroed anchor keeps the 100 pre-registration packets out of the expected count;
	// with a non-zero anchor this span would report 65% false loss.
	host.packetsReceived.Store(43) // 22 + 20 data + H3
	applyHeartbeat(track, host, testPacket("host-reg", 21))
	assertNoEvents(t, events)
}

func TestApplyHeartbeat_RestartGap(t *testing.T) {
	events := setupLogCapture(t)

	track := &receiverTracker{
		ctx:            pkgCtx,
		thresholds:     AlertConfig{PacketLossPercent: 5},
		stateDirectory: t.TempDir(),
	}
	// Rehydrated host (deserializeSavedState contract):
	// windowCount restored as packetsReceived, phantom baseline seeded, hasPriorHeartbeat true.
	host := &recvHostState{
		hasPriorHeartbeat: true,
		lossRingHead:      0,
		lossRingSize:      1,
	}
	host.lossRing[0] = lossRingEntry{count: 0, pkts: 0} // phantom at the persisted last heartbeat
	host.packetsReceived.Store(34)                      // windowCount at flush
	host.countBase.Store(0)

	// H1: first heartbeat after restart. Ring size 1: the rehydrated span
	// is not evaluated yet (one-behind semantics), it evaluates at H2.
	// 4 of the 40 span packets are lost; 34 arrived before the flush, 2 more by H1.
	applyHeartbeat(track, host, testPacket("host-restart", 40))
	assertNoEvents(t, events)

	// H2: no further span arrivals; 20 data + H1 write still in flight.
	// Span (t0, t1]: expected 40, observed 38, loss 5% - real loss, alert expected.
	host.packetsReceived.Store(38) // 37 + H2
	applyHeartbeat(track, host, testPacket("host-restart", 21))
	captured := waitForEvents(t, events, 1)
	if !strings.Contains(captured[0].Message, "Packet loss") ||
		!strings.Contains(captured[0].Message, "host-restart") {
		t.Fatalf("expected real-loss alert on second post-restart heartbeat, got: %s", captured[0].Message)
	}
}

func TestApplyHeartbeat_RecoveryLogging(t *testing.T) {
	const (
		interval = 60 * time.Second
		grace    = 200 * time.Millisecond
	)

	tests := []struct {
		name          string
		gap           time.Duration // time since the previous heartbeat; 0 = first heartbeat
		preAlertAtAgo time.Duration // 0 = no dead host alert fired
		wantEvent     bool
		wantSeverity  string
		wantContains  string
	}{
		{
			name:          "late arrival reports lateness only",
			gap:           interval + grace + 600*time.Millisecond,
			preAlertAtAgo: 400 * time.Millisecond,
			wantEvent:     true,
			wantSeverity:  logctx.InfoLog,
			wantContains:  "Late arrival only, no interval lost",
		},
		{
			name:          "missed interval reports absorption",
			gap:           2*interval + grace + 400*time.Millisecond,
			preAlertAtAgo: time.Second,
			wantEvent:     true,
			wantSeverity:  logctx.WarnLog,
			wantContains:  "1 interval(s) lost entirely",
		},
		{
			name:          "two missed intervals report absorption",
			gap:           3*interval + grace + 400*time.Millisecond,
			preAlertAtAgo: time.Second,
			wantEvent:     true,
			wantSeverity:  logctx.WarnLog,
			wantContains:  "2 interval(s) lost entirely",
		},
		{
			name:      "no alert during gap stays silent",
			gap:       5 * interval,
			wantEvent: false,
		},
		{
			name:          "first heartbeat stays silent",
			preAlertAtAgo: time.Second,
			wantEvent:     false,
		},
		{
			name:          "on-time arrival stays silent",
			gap:           interval - time.Second,
			preAlertAtAgo: time.Second,
			wantEvent:     false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			events := setupLogCapture(t)

			deadline := &atomic.Int64{}
			deadline.Store(int64(grace))
			track := &receiverTracker{
				ctx:            pkgCtx,
				thresholds:     AlertConfig{PacketLossPercent: 90},
				stateDirectory: t.TempDir(),
				packetDeadline: deadline,
			}
			lastHeartbeat := int64(0)
			if test.gap > 0 {
				lastHeartbeat = time.Now().Add(-test.gap).UnixNano()
			}
			host := testHost(int64(interval/time.Second), lastHeartbeat, 1, 0)
			if test.preAlertAtAgo > 0 {
				host.lastDeadAlertAt.Store(time.Now().Add(-test.preAlertAtAgo).UnixNano())
			}

			applyHeartbeat(track, host, testPacket("host-recovery", 10))

			if !test.wantEvent {
				assertNoEvents(t, events)
				return
			}
			captured := waitForEvents(t, events, 1)
			if captured[0].Severity != test.wantSeverity {
				t.Errorf("severity = %s, want %s", captured[0].Severity, test.wantSeverity)
			}
			if !strings.Contains(captured[0].Message, "host-recovery") ||
				!strings.Contains(captured[0].Message, test.wantContains) {
				t.Errorf("message = %q, want it to contain %q", captured[0].Message, test.wantContains)
			}
		})
	}
}
