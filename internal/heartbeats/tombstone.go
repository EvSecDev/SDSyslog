package heartbeats

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sdsyslog/internal/global"
	"slices"
	"strings"
)

// Stages tombstone file for host heartbeat disable
func RemoveHost(host, confPath string, dryRun bool) (err error) {
	if confPath == "" {
		err = fmt.Errorf("receiver config path must be supplied to remove heartbeats")
		return
	}
	if host == "" {
		err = fmt.Errorf("no hostname supplied to remove heartbeats for")
		return
	}

	if !isValidTombstoneHostname(host) {
		err = fmt.Errorf("supplied hostname is not a valid hostname text")
		return
	}

	stateDir, err := resolveStateDirectory(confPath)
	if err != nil {
		return
	}
	tombestonePath := filepath.Join(stateDir, tombstoneFileName)

	err = addTombstone(tombestonePath, host, dryRun)
	if err != nil {
		return
	}

	fmt.Printf("Staged tombstone file to remove heartbeats for host %q. Please reload or restart the receiver\n", host)
	return
}

// Resolves the heartbeat state directory from the receiver config.
// Applying the same default as the receiver defaults.
func resolveStateDirectory(confPath string) (stateDirectory string, err error) {
	// Subset struct from internal/receiver/types.go
	// Can't directly import json options from receiver due to import cycle.
	var cfg struct {
		Heartbeats struct {
			Enabled        bool   `json:"enabled"`
			StateDirectory string `json:"stateDirectory"`
		} `json:"heartbeats"`
	}
	configFile, err := os.ReadFile(confPath)
	if err != nil {
		err = fmt.Errorf("failed to read config file: %w", err)
		return
	}
	err = json.Unmarshal(configFile, &cfg)
	if err != nil {
		err = fmt.Errorf("invalid config syntax in '%s': %w", confPath, err)
		return
	}
	if !cfg.Heartbeats.Enabled {
		err = fmt.Errorf("heartbeats are not enabled in %s", confPath)
		return
	}
	if cfg.Heartbeats.StateDirectory == "" {
		stateDirectory = filepath.Join(global.DefaultStateDir, "heartbeats")
	} else {
		stateDirectory = cfg.Heartbeats.StateDirectory
	}
	return
}

// Reads the tombstone file into a set. Missing file yields an empty set.
// Strict: refuses to proceed if the file contains invalid entries, so an
// edit can never silently clobber unknown content.
func readTombstoneFile(path string) (hosts []string, err error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
			return
		}
		err = fmt.Errorf("failed to read tombstone file: %w", err)
		return
	}
	for _, line := range strings.Split(string(contents), "\n") {
		hostname := strings.TrimSpace(line)
		if hostname == "" {
			continue
		}
		if !isValidTombstoneHostname(hostname) {
			err = fmt.Errorf("tombstone file %s contains invalid entry %q; refusing to edit", path, hostname)
			return
		}
		hosts = append(hosts, hostname)
	}
	return
}

// Atomically rewrites the tombstone file.
func writeTombstoneFile(path string, hosts []string) (err error) {
	err = os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		err = fmt.Errorf("failed to create state directory: %w", err)
		return
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(path), tombstoneFileName+"*")
	if err != nil {
		err = fmt.Errorf("failed creating temp tombstone file: %w", err)
		return
	}
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
	}()
	var content string
	if len(hosts) > 0 {
		content = strings.Join(hosts, "\n") + "\n"
	}
	_, err = tmpFile.WriteString(content)
	if err != nil {
		err = fmt.Errorf("failed writing tombstone file: %w", err)
		return
	}
	err = os.Rename(tmpFile.Name(), path)
	if err != nil {
		err = fmt.Errorf("failed atomic swap for new tombstone file: %w", err)
		return
	}
	return
}

func addTombstone(path, hostname string, dryRun bool) (err error) {
	hosts, err := readTombstoneFile(path)
	if err != nil {
		return
	}
	if slices.Contains(hosts, hostname) {
		fmt.Printf("host %q is already tombstoned\n", hostname)
		return
	}
	if dryRun {
		fmt.Printf("[dry-run] would tombstone host %q in %s\n", hostname, path)
		return
	}
	hosts = append(hosts, hostname)
	err = writeTombstoneFile(path, hosts)
	if err != nil {
		return
	}
	return
}

// Reads current tombstones and removes matching hosts from current receiver state.
func applyTombstones(stateDirectory string) (mutationsMade bool, err error) {
	tombestonePath := filepath.Join(stateDirectory, tombstoneFileName)
	_, err = os.Stat(tombestonePath)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		// No-op
		err = nil
		return
	} else if err != nil {
		return
	}

	hosts, err := readTombstoneFile(tombestonePath)
	if err != nil {
		return
	}
	if len(hosts) == 0 {
		return
	}

	state := recvState.Load()
	if state == nil {
		err = fmt.Errorf("cannot apply tombstones: receiver state not initialized yet (bug)")
		return
	}

	state.hostMutex.Lock()
	if len(state.hostsByName) == 0 {
		state.hostMutex.Unlock()
		return
	}
	var removedHosts []string
	for _, tombstonedHost := range hosts {
		hostState, exists := state.hostsByName[tombstonedHost]
		if exists {
			hostState.stateLock.Lock()
			delete(state.hostsByName, tombstonedHost)
			hostState.stateLock.Unlock()

			removedHosts = append(removedHosts, tombstonedHost)
		}
	}
	state.hostMutex.Unlock()

	if !recvState.CompareAndSwap(state, state) {
		err = fmt.Errorf("receiver state was modified while applying tombstones, bailing")
		return
	}

	if len(removedHosts) > 0 {
		mutationsMade = true

		var remainingTombstones []string
		for _, tombstoneHost := range hosts {
			if !slices.Contains(removedHosts, tombstoneHost) {
				remainingTombstones = append(remainingTombstones, tombstoneHost)
			}
		}
		err = writeTombstoneFile(tombestonePath, remainingTombstones)
		if err != nil {
			err = fmt.Errorf("failed write-back of remaining tombstones: %w", err)
			return
		}
	}
	return
}

func isValidTombstoneHostname(hostname string) (valid bool) {
	if hostname == "" || len(hostname) > 253 {
		return
	}
	valid = !strings.ContainsAny(hostname, " \t\n\r/\\")
	return
}
