//nolint:dupl // intentionally mirrors assembler.go structure
package scaling

import (
	"context"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"time"
)

func (instance *Instance) scaleProcessor(ctx context.Context) {
	queue := instance.Managers.Proc.Inbox.ActiveWrite.Load()
	depth := queue.Metrics.Depth.Load()
	capacity := parsing.ToUint64(queue.Size)

	if capacity == 0 {
		return
	}

	utilizationPct := depth * 100 / capacity

	instanceList := instance.Managers.Proc.Instances.Load()
	currentCount := len(*instanceList)
	minCount := int(instance.Managers.Proc.Config.MinInstanceCount.Load())
	maxCount := int(instance.Managers.Proc.Config.MaxInstanceCount.Load())

	if utilizationPct >= processorQueueScaleUpPct {
		if currentCount >= maxCount {
			return
		}
		if time.Since(instance.lastProcessorScale) < minScaleInterval {
			return
		}
		instance.lastProcessorScale = time.Now()
		addedID := instance.Managers.Proc.AddInstance()
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled up processor (added id %d, queue utilization %d%%)\n", addedID, utilizationPct)
	} else if utilizationPct <= processorQueueScaleDownPct {
		if currentCount <= minCount {
			return
		}
		if time.Since(instance.lastProcessorScale) < minScaleInterval {
			return
		}
		instance.lastProcessorScale = time.Now()
		removedID := instance.Managers.Proc.RemoveLastInstance()
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled down processor (removed id %d, queue utilization %d%%)\n", removedID, utilizationPct)
	}
}
