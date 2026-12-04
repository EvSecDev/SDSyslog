package scaling

import (
	"context"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"time"
)

// Changes packet deadline value based on how often buckets are being timed out
func (instance *Instance) scaleTimeouts(ctx context.Context) {
	currentDeadline := time.Duration(instance.Managers.Assembler.Config.PacketDeadline.Load())

	var totalTimedOut uint64
	nonDrainingIDs := instance.Managers.Assembler.RoutingView.GetNonDrainingIDs()
	for _, shardID := range nonDrainingIDs {
		shardInst := instance.Managers.Assembler.RoutingView.GetShard(shardID)
		if shardInst == nil {
			continue
		}
		totalTimedOut += shardInst.Metrics.TimedOutBuckets.Load()
	}

	if totalTimedOut > 0 {
		if currentDeadline >= global.DefaultMaxPacketDeadline {
			return
		}
		if time.Since(instance.lastTimeoutScale) < currentDeadline {
			// Protect routing algorithm from multi-step scaling within packet deadline
			return
		}
		instance.lastTimeoutScale = time.Now()
		newDeadline := currentDeadline + packetTimeoutScaleUpStep
		instance.Managers.Assembler.Config.PacketDeadline.Store(int64(newDeadline))
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled up packet deadline from %dms to %dms (%d buckets timed out)\n",
			currentDeadline.Milliseconds(), newDeadline.Milliseconds(), totalTimedOut)
	} else {
		if currentDeadline <= global.DefaultMinPacketDeadline {
			return
		}
		if time.Since(instance.lastTimeoutScale) < currentDeadline {
			// Protect routing algorithm from multi-step scaling within packet deadline
			return
		}
		instance.lastTimeoutScale = time.Now()
		newDeadline := currentDeadline - packetTimeoutScaleDownStep
		instance.Managers.Assembler.Config.PacketDeadline.Store(int64(newDeadline))
		logctx.LogEvent(ctx, logctx.VerbosityProgress, logctx.InfoLog,
			"Scaled down packet deadline from %dms to %dms\n",
			currentDeadline.Milliseconds(), newDeadline.Milliseconds())
	}
}
