//nolint:dupl // intentionally mirrors assembler.go structure
package scaling

import (
	"context"
	"sdsyslog/internal/logctx"
	"time"
)

func (instance *Instance) scaleAssembler(ctx context.Context) {
	routingView := instance.Managers.Assembler.RoutingView
	nonDrainingIDs := routingView.GetNonDrainingIDs()
	currentCount := len(nonDrainingIDs)
	minCount := int(instance.Managers.Assembler.Config.MinInstanceCount.Load())
	maxCount := int(instance.Managers.Assembler.Config.MaxInstanceCount.Load())

	var totalBuckets uint64
	for _, shardID := range nonDrainingIDs {
		shardInst := routingView.GetShard(shardID)
		if shardInst == nil {
			continue
		}
		totalBuckets += shardInst.Metrics.TotalBuckets.Load()
	}

	if totalBuckets >= assemblerBucketScaleUp {
		// No scaling if we are at the max
		if currentCount >= maxCount {
			return
		}
		if time.Since(instance.lastAssemblerScale) < minScaleInterval {
			return
		}
		instance.lastAssemblerScale = time.Now()
		newID := instance.Managers.Assembler.AddInstance()
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled up assembler (added id %s, total buckets %d)\n", newID, totalBuckets)
	} else if totalBuckets <= assemblerBucketScaleDown {
		// No scaling if we are at the min
		if currentCount <= minCount {
			return
		}
		if time.Since(instance.lastAssemblerScale) < minScaleInterval {
			return
		}
		instance.lastAssemblerScale = time.Now()
		removedID := instance.Managers.Assembler.RemoveOldestInstance()
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled down assembler (removed id %s, total buckets %d)\n", removedID, totalBuckets)
	}
}
