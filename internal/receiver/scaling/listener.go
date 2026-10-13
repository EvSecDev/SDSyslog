package scaling

import (
	"context"
	"sdsyslog/internal/logctx"
	"time"
)

func (instance *Instance) scaleListener(ctx context.Context) {
	instanceList := instance.Managers.Input.Instances.Load()
	instances := *instanceList

	var totalBusyNs uint64
	for _, listenerInst := range instances {
		totalBusyNs += listenerInst.Metrics.BusyNs.Load()
	}

	now := time.Now()
	elapsedNs := now.Sub(instance.lastListenerCheckAt)
	if elapsedNs <= 0 {
		instance.lastListenerBusyNs = totalBusyNs
		instance.lastListenerCheckAt = now
		return
	}

	// Busy metric drops below the last value when the metric collector runs, or when an instance is removed.
	// In that case a valid per-interval delta does not exist.
	// So re-baseline and *skip this interval* instead of letting the subtraction underflow into an incorrect scale-up.
	if totalBusyNs < instance.lastListenerBusyNs {
		instance.lastListenerBusyNs = totalBusyNs
		instance.lastListenerCheckAt = now
		return
	}

	deltaBusyNs := totalBusyNs - instance.lastListenerBusyNs
	instance.lastListenerBusyNs = totalBusyNs
	instance.lastListenerCheckAt = now

	totalAvailableNs := elapsedNs.Nanoseconds() * int64(len(instances))
	if totalAvailableNs <= 0 {
		return
	}

	busyPct := deltaBusyNs * 100 / uint64(totalAvailableNs)

	currentCount := len(instances)
	minCount := int(instance.Managers.Input.Config.MinInstanceCount.Load())
	maxCount := int(instance.Managers.Input.Config.MaxInstanceCount.Load())

	if busyPct >= listenerBusyScaleUpPct {
		if currentCount >= maxCount {
			return
		}
		if time.Since(instance.lastListenerScale) < minScaleInterval*10 {
			return
		}
		instance.lastListenerScale = now
		addedID, addErr := instance.Managers.Input.AddInstance()
		if addErr != nil {
			logctx.LogStdErr(ctx, "Failed to scale up listener: %v\n", addErr)
			return
		}
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled up listener (added id %d, busy %d%%)\n", addedID, busyPct)
	} else if busyPct <= listenerBusyScaleDownPct {
		if currentCount <= minCount {
			return
		}
		if time.Since(instance.lastListenerScale) < minScaleInterval*10 {
			return
		}
		instance.lastListenerScale = now
		removedID := instance.Managers.Input.RemoveLastInstance()
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled down listener (removed id %d, busy %d%%)\n", removedID, busyPct)
	}
}
