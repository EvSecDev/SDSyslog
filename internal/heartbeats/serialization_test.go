package heartbeats

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSerializeRoundTrip(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	const (
		hostA = "host-a.example"
		hostB = "host-b"
	)

	track := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName: map[string]*recvHostState{
			hostA: testHost(60, 1700000000000000000, 105, 40), // windowCount 65
			hostB: testHost(300, 1700000060000000000, 7, 7),   // windowCount 0
		},
	}
	storeTracker(t, track)

	snapshot := serializeState()
	if snapshot == nil {
		t.Fatal("serializeState returned nil for non-nil tracker")
	}

	// Format check: base64(hostname),interval,lastHeartbeatNs,windowCount
	lines := strings.Split(string(snapshot), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d: %q", len(lines), snapshot)
	}
	byHost := make(map[string][4]string, len(lines))
	for _, line := range lines {
		fields := strings.Split(line, ",")
		if len(fields) != 4 {
			t.Fatalf("expected 4 fields, got %d: %q", len(fields), line)
		}
		hostBytes, err := base64.StdEncoding.DecodeString(fields[0])
		if err != nil {
			t.Fatalf("hostname field not valid base64: %q: %v", fields[0], err)
		}
		byHost[string(hostBytes)] = [4]string(fields)
	}
	got, want := byHost[hostA], [4]string{
		base64.StdEncoding.EncodeToString([]byte(hostA)), "60", "1700000000000000000", "65",
	}
	if got != want {
		t.Errorf("line for %s = %v, want %v", hostA, got, want)
	}

	got, want = byHost[hostB], [4]string{
		base64.StdEncoding.EncodeToString([]byte(hostB)), "300", "1700000060000000000", "0",
	}
	if got != want {
		t.Errorf("line for %s = %v, want %v", hostB, got, want)
	}

	// Rehydrate into a fresh tracker and verify the full contract
	fresh := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName:    make(map[string]*recvHostState),
	}
	storeTracker(t, fresh)
	deserializeSavedState(pkgCtx, snapshot)

	if len(fresh.hostsByName) != 2 {
		t.Fatalf("expected 2 hosts after rehydration, got %d", len(fresh.hostsByName))
	}
	assertRehydrated(t, fresh.hostsByName[hostA], 60, 1700000000000000000, 65)
	assertRehydrated(t, fresh.hostsByName[hostB], 300, 1700000060000000000, 0)
}

func TestDeserializeSkipsMalformedLines(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	const validHost = "valid-host"
	validLine := base64.StdEncoding.EncodeToString([]byte(validHost)) + ",60,1700000000000000000,5"

	malformed := []string{
		"",                          // empty line
		"singlefield",               // 1 field
		"Zm9v,60,123",               // 3 fields: no such format
		"aGVsbG8=,60,123,4,EXTRA",   // 5 fields
		"!!!not-base64!!!,60,123,4", // invalid base64
		",60",                       // empty hostname
		"aGVsbG8=,0,123,4",          // zero interval
		"aGVsbG8=,-5,123,4",         // negative interval
		"aGVsbG8=,abc,123,4",        // non-numeric interval
		"aGVsbG8=,60,abc,4",         // non-numeric lastSeen
		"aGVsbG8=,60,-1,4",          // negative lastSeen
		"aGVsbG8=,60,123,abc",       // non-numeric windowCount
		"aGVsbG8=,60,123,-1",        // negative windowCount
	}
	all := append(append([]string{}, malformed...), validLine)

	fresh := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName:    make(map[string]*recvHostState),
	}
	storeTracker(t, fresh)
	deserializeSavedState(pkgCtx, []byte(strings.Join(all, "\n")))

	if len(fresh.hostsByName) != 1 {
		t.Fatalf("expected exactly 1 host, got %d", len(fresh.hostsByName))
	}
	assertRehydrated(t, fresh.hostsByName[validHost], 60, 1700000000000000000, 5)
}

func TestDeserializeAllMalformedLeavesState(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	existing := testHost(60, 111, 10, 4)
	track := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName:    map[string]*recvHostState{"existing": existing},
	}
	storeTracker(t, track)

	deserializeSavedState(pkgCtx, []byte("garbage\nsingle,field,3\n"))

	if len(track.hostsByName) != 1 {
		t.Fatalf("state changed: %d host(s), want 1", len(track.hostsByName))
	}
	if track.hostsByName["existing"] != existing {
		t.Error("existing host replaced")
	}
}

func TestDeserializeDuplicateHostname(t *testing.T) {
	events := setupLogCapture(t)

	const host = "dup-host"
	first := base64.StdEncoding.EncodeToString([]byte(host)) + ",60,1700000000000000000,5"
	second := base64.StdEncoding.EncodeToString([]byte(host)) + ",120,1700000000000000001,6"

	fresh := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName:    make(map[string]*recvHostState),
	}
	storeTracker(t, fresh)
	deserializeSavedState(pkgCtx, []byte(first+"\n"+second))

	if len(fresh.hostsByName) != 1 {
		t.Fatalf("expected 1 host, got %d", len(fresh.hostsByName))
	}

	got := fresh.hostsByName[host].interval.Load()
	if got != 60 {
		t.Errorf("interval = %d, want 60 (first occurrence wins)", got)
	}

	captured := waitForEvents(t, events, 1)
	if !strings.Contains(captured[0].Message, "Duplicate hostname") ||
		!strings.Contains(captured[0].Message, host) {
		t.Fatalf("unexpected warning: %s", captured[0].Message)
	}
}

func TestDeserializeNeverOverwritesExistingState(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	track := &receiverTracker{
		stateDirectory: t.TempDir(),
		hostsByName:    map[string]*recvHostState{"existing": testHost(60, 111, 10, 4)},
	}
	storeTracker(t, track)

	incoming := base64.StdEncoding.EncodeToString([]byte("incoming")) + ",60,222,3"
	deserializeSavedState(pkgCtx, []byte(incoming))

	if len(track.hostsByName) != 1 {
		t.Fatalf("host count changed: %d, want 1", len(track.hostsByName))
	}
	if track.hostsByName["incoming"] != nil {
		t.Error("incoming host added; existing state must never be overwritten")
	}
}

func TestSerializeNilState(t *testing.T) {
	recvState.Store(nil)
	t.Cleanup(func() { recvState.Store(nil) })

	got := serializeState()
	if got != nil {
		t.Errorf("serializeState with nil tracker = %q, want nil", got)
	}
}

// Full on-disk round trip through the real write and read paths.
func TestStateFileRoundTrip(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	const host = "file-host"
	dir := t.TempDir()
	track := &receiverTracker{
		stateDirectory: dir,
		hostsByName:    map[string]*recvHostState{host: testHost(60, 1700000000000000000, 100, 90)},
	}
	storeTracker(t, track)

	err := writeReceiverState(dir)
	if err != nil {
		t.Fatalf("writeReceiverState: %v", err)
	}
	_, err = os.Stat(filepath.Join(dir, stateFileName))
	if err != nil {
		t.Fatalf("state file missing after write: %v", err)
	}

	// Wipe, then reload through the real read path
	track.hostMutex.Lock()
	track.hostsByName = make(map[string]*recvHostState)
	track.hostMutex.Unlock()

	readReceiverState(pkgCtx, dir)

	assertRehydrated(t, track.hostsByName[host], 60, 1700000000000000000, 10)
}

func TestReadReceiverStateNoFile(t *testing.T) {
	events := setupLogCapture(t)
	defer assertNoEvents(t, events)

	track := &receiverTracker{
		stateDirectory: t.TempDir(), // empty directory
		hostsByName:    make(map[string]*recvHostState),
	}
	storeTracker(t, track)

	readReceiverState(pkgCtx, track.stateDirectory) // must be a silent no-op

	if len(track.hostsByName) != 0 {
		t.Errorf("hosts = %d after no-file read, want 0", len(track.hostsByName))
	}
}
