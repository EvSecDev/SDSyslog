package heartbeats

import (
	"context"
	"os"
	"runtime/debug"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"sdsyslog/pkg/protocol"
	"time"
)

func IncrementSent() {
	state := sendState.Load()
	if state == nil {
		return
	}
	state.counter.Add(1)
}

func sendHeartbeats(ctx context.Context) {
	state := sendState.Load()
	localHostname, _ := os.Hostname()

	// Kick off initial heartbeat immediately (not waiting for first tick).
	// Otherwise, reloads cause dead host messages on sender (since an entire interval will have passed)
	sendHeartbeat(ctx, localHostname)

	heartbeats := time.NewTicker(state.interval)
	defer heartbeats.Stop()

	var iter uint64
	const refreshMask = 1024 - 1

	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeats.C:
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

			sendHeartbeat(ctx, localHostname)

			// Local hostname periodic refresh
			iter++
			if iter&refreshMask == 0 {
				newName, err := os.Hostname()
				if err == nil && newName != localHostname {
					localHostname = newName
				} else if err != nil {
					logctx.LogStdWarn(ctx, "failed to refresh current local hostname: %w\n", err)
				}
			}
		}()
	}
}

func sendHeartbeat(ctx context.Context, localHostname string) {
	state := sendState.Load()
	if state == nil {
		return
	}

	// The count is swapped out before enqueue.
	// (so the next interval starts clean even if this heartbeat is delayed)
	sentCount := state.counter.Swap(0)
	heartbeatPacket := &protocol.Message{
		Timestamp: time.Now(),
		Hostname:  localHostname,
		Fields: map[string]any{
			CtxKeyID:              true,
			CtxKeyIntervalSeconds: int64(state.interval.Seconds()),
			CtxKeyPacketCount:     sentCount,
		},
		Data: []byte("a"),
	}

	err := state.assemblerInbox.Push(
		heartbeatPacket,
		parsing.ToUint64(heartbeatPacket.Size()),
	)
	if err != nil {
		// Preserve the count.
		// It merges into the next heartbeat (one interval of lateness)
		// instead of opening a silent gap the receiver can never reconcile.
		state.counter.Add(sentCount)
		logctx.LogStdErr(ctx,
			"Failed to enqueue heartbeat packet (count preserved for next heartbeat): %w\n", err)
	}
}
