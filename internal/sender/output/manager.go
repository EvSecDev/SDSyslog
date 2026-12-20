// Manages output writer worker instance. Handles writing final fragmented log messages to configured network destinations
package output

import (
	"context"
	"fmt"
	"net"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/parsing"
	"sdsyslog/internal/queue/mpmc"
)

// Creates new instance manager (and its own inbox)
func (config *ManagerConfig) NewManager(ctx context.Context) (new *Manager, err error) {
	err = config.validate()
	if err != nil {
		err = fmt.Errorf("invalid configuration: %w", err)
		return
	}

	// Add log context
	ctx = logctx.AppendCtxTag(ctx, logctx.NSmOutput)
	defer func() { ctx = logctx.RemoveLastCtxTag(ctx) }()

	// Setup destination network connection
	destinationConnection, err := net.DialUDP("udp", config.SourceAddress, config.DestAddress)
	if err != nil {
		err = fmt.Errorf("failed to open udp socket: %w", err)
		return
	}

	// Setup input queue
	inQueue, err := mpmc.New[[]byte](logctx.GetTagList(ctx),
		parsing.ToUint64(config.QueueCapacity),
		global.MinValue(config.QueueCapacity),
		global.MaxValue(config.QueueCapacity))
	if err != nil {
		return
	}

	// Setup priority input queue
	priorityInQueue, err := mpmc.New[[]byte](logctx.GetTagList(ctx),
		parsing.ToUint64(config.QueueCapacity),
		global.MinValue(config.QueueCapacity),
		global.MaxValue(config.QueueCapacity))
	if err != nil {
		return
	}

	// Setup rate limiter for the standard queue
	var rateLimiter *TokenBucket
	if config.RateLimitEnabled {
		rateLimiter = NewTokenBucket(config.RateLimitPacketsPerSecond, config.RateLimitBurstPackets)
	}

	startInstances := make([]*Instance, 0, config.InstanceCount.Load())

	new = &Manager{
		Config:          config,
		InQueue:         inQueue,
		PriorityInQueue: priorityInQueue,
		outDest:         destinationConnection,
		rateLimiter:     rateLimiter,
		ctx:             ctx,
	}
	new.Instances.Store(&startInstances)
	return
}

// Checks manager configuration for invalid/missing values
func (config *ManagerConfig) validate() (err error) {
	if config.QueueCapacity == 0 {
		err = fmt.Errorf("empty QueueCapacity")
	}
	if config.InstanceCount.Load() == 0 {
		err = fmt.Errorf("empty InstanceCount")
	}
	if config.SourceAddress == nil {
		err = fmt.Errorf("empty source address")
	}
	if config.DestAddress == nil {
		err = fmt.Errorf("empty destination address")
	}
	if config.RateLimitEnabled {
		if config.RateLimitPacketsPerSecond <= 0 {
			err = fmt.Errorf("empty rate limit packets per second")
		}
		if config.RateLimitBurstPackets <= 0 {
			err = fmt.Errorf("empty rate limit burst packets")
		}
	}
	return
}
