// Package for managing sending and receiving heartbeats and detecting dead senders and packet loss
package heartbeats

import (
	"context"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/queue/mpmc"
	"sdsyslog/pkg/protocol"
	"sync/atomic"
	"time"
)

var (
	recvState atomic.Pointer[receiverTracker]
	sendState atomic.Pointer[senderTracker]
)

// Initializes package-local receiver state tracker for heartbeats across all hosts.
// Can be called multiple times safely, but NOT concurrently.
func NewReceiver(ctx context.Context,
	stateDirectory string,
	thresholds AlertConfig,
	packetDeadline *atomic.Int64,
) {
	if recvState.Load() != nil {
		// No-op when already initialized
		return
	}
	ctx = logctx.AppendCtxTag(ctx, logctx.NSHB)

	state := &receiverTracker{
		ctx:            ctx,
		thresholds:     thresholds,
		stateDirectory: stateDirectory,
		packetDeadline: packetDeadline,
		hostsByName:    make(map[string]*recvHostState),
	}
	recvState.Store(state)
	readReceiverState(ctx, state.stateDirectory)
	go recvStateSaver(ctx, state.stateDirectory)
	go deadHostDetector(ctx)
}

// Initialize package-local sender state tracker for sending heartbeats for this host.
// Begins sending heartbeats on the interval immediately.
// Can be called multiple times safely, but NOT concurrently.
func NewSender(ctx context.Context, interval time.Duration, assemblerInbox *mpmc.Queue[*protocol.Message]) {
	if sendState.Load() != nil {
		// No-op when already initialized
		return
	}
	ctx = logctx.AppendCtxTag(ctx, logctx.NSHB)

	state := &senderTracker{
		assemblerInbox: assemblerInbox,
		interval:       interval,
	}
	sendState.Store(state)
	go sendHeartbeats(ctx)
}
