package heartbeats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sdsyslog/internal/logctx"
	"time"
)

// Wipes runtime state and resets package level variables to pre-init stage.
func Reset() {
	recvState.Store(nil)
	sendState.Store(nil)
}

// Synchronously writes current receiver heartbeat state to disk.
func ManualStateFlush() (err error) {
	state := recvState.Load()
	if state == nil {
		return
	}
	err = writeReceiverState(state.stateDirectory)
	if err != nil {
		err = fmt.Errorf("failed saving state: %w", err)
		return
	}
	return
}

// Periodic and shutdown state saver for receiver
func recvStateSaver(ctx context.Context, stateDirectory string) {
	flushInterval := time.NewTicker(stateFlushInterval)
	defer flushInterval.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		func() {
			// Record panics and continue working
			defer func() {
				fatalError := recover()
				if fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx,
						"panic in heartbeat worker: %v\n%s", fatalError, stack)
				}
			}()

			select {
			case <-ctx.Done():
				err := writeReceiverState(stateDirectory)
				if err != nil {
					logctx.LogStdErr(ctx,
						"Failed saving state: %w\n", err)
				}
				return
			case <-flushInterval.C:
				err := writeReceiverState(stateDirectory)
				if err != nil {
					logctx.LogStdErr(ctx,
						"Failed saving state: %w\n", err)
				}
			}
		}()
	}
}

// Flushes the current receiver state to the state directory on disk
func writeReceiverState(dir string) (err error) {
	state := recvState.Load()
	if state == nil {
		// Not initialized, or reset during shutdown
		return
	}

	state.hostMutex.RLock()
	isEmpty := len(state.hostsByName) == 0
	state.hostMutex.RUnlock()
	if isEmpty {
		err = os.Remove(filepath.Join(dir, stateFileName))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("failed removing emptied state file: %w", err)
		}
		return
	}

	statePath := filepath.Join(dir, stateFileName)

	tmpFile, err := os.CreateTemp(dir, stateFileName+"*")
	if err != nil {
		err = fmt.Errorf("failed creating temp state file: %w", err)
		return
	}
	defer func() {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
	}()
	stateSnapshot := serializeState()
	if len(stateSnapshot) == 0 {
		return
	}
	_, err = tmpFile.Write(stateSnapshot)
	if err != nil {
		err = fmt.Errorf("failed state write to tmp file: %w", err)
		return
	}
	err = os.Rename(tmpFile.Name(), statePath)
	if err != nil {
		err = fmt.Errorf("failed atomic swap for new state file: %w", err)
		return
	}
	return
}

// Loads any existing receiver state into the package-level tracker
func readReceiverState(ctx context.Context, stateDirectory string) {
	stateFile := filepath.Join(stateDirectory, stateFileName)
	_, err := os.Stat(stateFile)
	if err != nil && errors.Is(err, os.ErrNotExist) {
		// No-op
		return
	} else if err != nil {
		logctx.LogStdErr(ctx,
			"Failed checking state file: %w\n", err)
		return
	}

	stateContents, err := os.ReadFile(stateFile)
	if err != nil {
		logctx.LogStdErr(ctx,
			"Failed reading state file: %w\n", err)
		return
	}

	deserializeSavedState(ctx, stateContents)

	mutationsMade, err := applyTombstones(stateDirectory)
	if err != nil {
		logctx.LogStdErr(ctx,
			"Failed applying pending heartbeat tombstones: %w\n", err)
		return
	} else if mutationsMade {
		// Immediately write back any mutations to the runtime state
		err = writeReceiverState(stateDirectory)
		if err != nil {
			baseErr := "Failed state write-back after applying tombstones"
			logctx.LogStdErr(ctx,
				"%s (tombstone hosts will re-appear on next restart): %w\n",
				baseErr, err)
			return
		}
	}
}
