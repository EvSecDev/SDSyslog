package heartbeats

import (
	"context"
	"sdsyslog/internal/logctx"
	"sdsyslog/pkg/protocol"
	"testing"
	"time"
)

// Wires pkgCtx to a capture logger for the duration of the test.
// Returns the raw event stream.
func setupLogCapture(t *testing.T) (events <-chan logctx.Event) {
	t.Helper()

	done := make(chan struct{})
	ctx := logctx.New(context.Background(), "heartbeats-test", logctx.VerbosityStandard, done)
	logger := logctx.GetLogger(ctx)
	events = logger.SetRawOutput()
	logctx.StartOutput(ctx)

	pkgCtx = ctx
	pkgCtx = ctx
	t.Cleanup(func() {
		close(done)
		logger.Wake()
		logger.Wait()
		pkgCtx = nil
	})
	return
}

// Waits until count events arrive on the stream or fails the test.
func waitForEvents(t *testing.T, events <-chan logctx.Event, count int) (captured []logctx.Event) {
	t.Helper()

	deadline := time.Now().Add(eventWaitTimeout)
	captured = make([]logctx.Event, 0, count)
	for len(captured) < count {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d log event(s), got %d: %v", count, len(captured), captured)
		}
		select {
		case event := <-events:
			captured = append(captured, event)
		case <-time.After(5 * time.Millisecond):
		}
	}
	return
}

// Fails the test if any event arrives within the quiet period.
func assertNoEvents(t *testing.T, events <-chan logctx.Event) {
	t.Helper()

	deadline := time.Now().Add(quietCheckPeriod)
	for time.Now().Before(deadline) {
		select {
		case event := <-events:
			t.Fatalf("unexpected log event: %s", event.Message)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func testPacket(hostname string, packetCount uint64) (packet *protocol.Payload) {
	packet = &protocol.Payload{
		Hostname: hostname,
		CustomFields: map[string]any{
			CtxKeyID:              true,
			CtxKeyIntervalSeconds: int64(60),
			CtxKeyPacketCount:     packetCount,
		},
	}
	return
}

// Builds a recvHostState in the shape a live host has.
func testHost(interval int64, lastHeartbeat int64, received, countBase uint64) *recvHostState {
	host := &recvHostState{}
	host.cfgWriteOnce.Do(func() {
		host.enabled.Store(true)
		host.interval.Store(interval)
	})
	host.lastHeartbeatAt.Store(lastHeartbeat)
	host.packetsReceived.Store(received)
	host.countBase.Store(countBase)
	host.hasPriorHeartbeat = true
	return host
}

// Stores a tracker as the package-level state; nils it after the test.
func storeTracker(t *testing.T, track *receiverTracker) {
	t.Helper()
	recvState.Store(track)
	t.Cleanup(func() { recvState.Store(nil) })
}

// Verifies the rehydration contract for a deserialized host.
func assertRehydrated(t *testing.T, host *recvHostState, interval int64, lastHeartbeat int64, windowCount uint64) {
	t.Helper()

	if host == nil {
		t.Fatal("host not found after rehydration")
	}
	if !host.enabled.Load() {
		t.Error("enabled = false, want true")
	}
	gotInterval := host.interval.Load()
	if gotInterval != interval {
		t.Errorf("interval = %d, want %d", gotInterval, interval)
	}
	gotLastHB := host.lastHeartbeatAt.Load()
	if gotLastHB != lastHeartbeat {
		t.Errorf("lastHeartbeatAt = %d, want %d", gotLastHB, lastHeartbeat)
	}
	gotWindowCnt := host.packetsReceived.Load()
	if gotWindowCnt != windowCount {
		t.Errorf("packetsReceived = %d, want windowCount %d", gotWindowCnt, windowCount)
	}
	gotCountBase := host.countBase.Load()
	if gotCountBase != 0 {
		t.Errorf("countBase = %d, want 0 after load", gotCountBase)
	}
	if !host.hasPriorHeartbeat {
		t.Error("hasPriorHeartbeat = false, want true for ingested host")
	}
	if host.lossRingSize != 1 || host.lossRingHead != 0 {
		t.Errorf("lossRing = {size: %d, head: %d}, want phantom baseline {size: 1, head: 0}",
			host.lossRingSize, host.lossRingHead)
	}
	gotLossRing := host.lossRing[0]
	if gotLossRing != (lossRingEntry{count: 0, pkts: 0, at: lastHeartbeat}) {
		t.Errorf("phantom baseline = {count: %d, p: %d, at: %d}, want {count: 0, p: 0, at: %d}",
			gotLossRing.count, gotLossRing.pkts, gotLossRing.at, lastHeartbeat)
	}
}
