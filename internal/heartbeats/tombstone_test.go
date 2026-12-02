package heartbeats

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestTombstoneDrain(t *testing.T) {
	cases := []struct {
		name               string
		mapHosts           []string
		tombstoneFile      bool
		tombstoneHosts     []string
		wantMutations      bool
		wantMapHosts       []string
		wantTombstoneHosts []string
	}{
		{
			name:               "overlap: drains matched, keeps residual",
			mapHosts:           []string{"host-a", "host-b", "host-c"},
			tombstoneFile:      true,
			tombstoneHosts:     []string{"host-a", "host-d"},
			wantMutations:      true,
			wantMapHosts:       []string{"host-b", "host-c"},
			wantTombstoneHosts: []string{"host-d"},
		},
		{
			name:               "full drain: last host removed",
			mapHosts:           []string{"host-a"},
			tombstoneFile:      true,
			tombstoneHosts:     []string{"host-a"},
			wantMutations:      true,
			wantMapHosts:       nil,
			wantTombstoneHosts: nil,
		},
		{
			name:               "no match: nothing changes",
			mapHosts:           []string{"host-a"},
			tombstoneFile:      true,
			tombstoneHosts:     []string{"host-z"},
			wantMutations:      false,
			wantMapHosts:       []string{"host-a"},
			wantTombstoneHosts: []string{"host-z"},
		},
		{
			name:               "empty map: clean no-op (no deadlock)",
			mapHosts:           nil,
			tombstoneFile:      true,
			tombstoneHosts:     []string{"host-a"},
			wantMutations:      false,
			wantMapHosts:       nil,
			wantTombstoneHosts: []string{"host-a"},
		},
		{
			name:               "no tombstone file: no-op",
			mapHosts:           []string{"host-a"},
			tombstoneFile:      false,
			tombstoneHosts:     nil,
			wantMutations:      false,
			wantMapHosts:       []string{"host-a"},
			wantTombstoneHosts: nil,
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			hosts := make(map[string]*recvHostState, len(tt.mapHosts))
			for _, name := range tt.mapHosts {
				hosts[name] = testHost(60, 1700000000000000000, 100, 90)
			}
			track := &receiverTracker{stateDirectory: dir, hostsByName: hosts}
			storeTracker(t, track)

			if tt.tombstoneFile {
				writeTestTombstone(t, dir, tt.tombstoneHosts)
			}

			mutationsMade, err := applyTombstones(dir)
			if err != nil {
				t.Fatalf("applyTombstones: %v", err)
			}
			if mutationsMade != tt.wantMutations {
				t.Errorf("mutationsMade = %v, want %v", mutationsMade, tt.wantMutations)
			}

			gotMap := sortedMapHosts(t, track)
			if !slices.Equal(gotMap, tt.wantMapHosts) {
				t.Errorf("map hosts = %v, want %v", gotMap, tt.wantMapHosts)
			}

			gotTomb := readTestTombstone(t, dir)
			slices.Sort(gotTomb)
			if !slices.Equal(gotTomb, tt.wantTombstoneHosts) {
				t.Errorf("tombstone hosts = %v, want %v", gotTomb, tt.wantTombstoneHosts)
			}
		})
	}
}

func sortedMapHosts(t *testing.T, track *receiverTracker) (names []string) {
	t.Helper()
	track.hostMutex.RLock()
	defer track.hostMutex.RUnlock()
	names = make([]string, 0, len(track.hostsByName))
	for name := range track.hostsByName {
		names = append(names, name)
	}
	slices.Sort(names)
	return
}

func writeTestTombstone(t *testing.T, dir string, hosts []string) {
	t.Helper()
	err := writeTombstoneFile(filepath.Join(dir, tombstoneFileName), hosts)
	if err != nil {
		t.Fatalf("writeTestTombstone: %v", err)
	}
}

func readTestTombstone(t *testing.T, dir string) (hosts []string) {
	t.Helper()
	hosts, err := readTombstoneFile(filepath.Join(dir, tombstoneFileName))
	if err != nil {
		t.Fatalf("readTestTombstone: %v", err)
	}
	return
}
