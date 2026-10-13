package listener

import (
	"fmt"
	"sdsyslog/internal/ebpf"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/network"
	"strconv"
	"time"
)

// Used by scaler to wait for listener to encounter high volume of traffic.
func (manager *Manager) WakeScaler() (wakeScaler <-chan struct{}) {
	return manager.wakeScaler
}

// Used by scaler to stop polling when listener volume is below threshold.
func (manager *Manager) SleepScaler() (sleepScaler <-chan struct{}) {
	return manager.sleepScaler
}

// Create additional ingest instance
func (manager *Manager) AddInstance() (id int, err error) {
	if manager == nil {
		return
	}

	conn, err := network.ReuseUDPPort(manager.Config.ListenSocket)
	if err != nil {
		err = fmt.Errorf("failed to reuse port: %w", err)
		return
	}

	ingestInstance := manager.newWorker(conn)

	for {
		oldListPtr := manager.Instances.Load()
		oldList := *oldListPtr

		// Copy slice
		newList := make([]*Instance, len(oldList)+1)
		copy(newList, oldList)
		newList[len(oldList)] = ingestInstance

		if manager.Instances.CompareAndSwap(oldListPtr, &newList) {
			id = len(oldList)
			break
		}
	}

	// Create new context for worker
	ingestInstance.ctx, ingestInstance.cancel = logctx.NewCancelWithValues(manager.ctx, logctx.NSListen, strconv.Itoa(id))

	ingestInstance.wg.Go(func() {
		ingestInstance.run()
	})
	return
}

// Removes the last added instance
func (manager *Manager) RemoveLastInstance() (removedID int) {
	if manager == nil {
		return
	}

	var ingestInstance *Instance
	for {
		oldListPtr := manager.Instances.Load()
		oldList := *oldListPtr

		if len(oldList) == 0 {
			return
		}

		lastIndex := len(oldList) - 1
		ingestInstance = oldList[lastIndex]

		newList := make([]*Instance, lastIndex)
		copy(newList, oldList[:lastIndex])

		if manager.Instances.CompareAndSwap(oldListPtr, &newList) {
			removedID = lastIndex
			break
		}
	}
	if ingestInstance == nil {
		return
	}

	var dataLeft int
	if ingestInstance.conn != nil {
		// Mark draining (if supported)
		cookie, err := ebpf.GetSocketCookie(ingestInstance.conn)
		if err != nil {
			logctx.LogStdErr(manager.ctx,
				"Listener %d: failed to get cookie for socket: %w\n", removedID, err)
		}

		err = ebpf.MarkSocketDraining(ebpf.KernelDrainMapPath, cookie)
		if err != nil {
			logctx.LogStdErr(manager.ctx,
				"Listener %d: failed to set socket as draining: %w\n", removedID, err)
		}

		// Wait for drain.
		// With eBPF, this ensures that there is nothing left to read (new packets already cannot arrive)
		// Without eBPF, this is just a heuristic. It attempts to time a silent period in the network, but guarantees nothing.
		dataLeft, err = network.WaitUntilEmptySocket(ingestInstance.conn)
		if err != nil {
			logctx.LogStdErr(manager.ctx,
				"Listener %d: failed to wait for socket buffer drain: %w\n", removedID, err)
		}
	}
	if ingestInstance.cancel != nil {
		ingestInstance.cancel()
	}
	if ingestInstance.conn != nil {
		// Kick the listener read up to the context-is-cancelled block
		err := ingestInstance.conn.SetReadDeadline(time.Now())
		if err != nil {
			logctx.LogStdErr(manager.ctx,
				"Listener %d: failed to set read deadline for socket (worker shutdown might timeout): %w\n", removedID, err)
		}

		// Worker unblocked, bound the wait for its cleanup
		done := make(chan struct{})
		go func() {
			ingestInstance.wg.Wait()
			close(done)
		}()

		shutdownTimeout := 2 * time.Second
		select {
		case <-done:
		case <-time.After(shutdownTimeout):
			logctx.LogStdWarn(manager.ctx, "Timeout: listener worker did not shutdown within %v seconds after cancellation\n",
				shutdownTimeout.Seconds())
			return
		}
	}

	if dataLeft > 0 {
		logctx.LogStdWarn(manager.ctx,
			"Listener %d: Socket was closed with %d bytes left in the buffer\n", removedID, dataLeft)
	}
	return
}
