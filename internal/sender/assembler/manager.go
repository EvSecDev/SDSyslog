// Manages assembler worker instances. Fragments log messages into pieces fitting within maximum payload size for network
package assembler

import (
	"context"
	"fmt"
	"sdsyslog/internal/crypto/random"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"sdsyslog/internal/network"
	"sdsyslog/internal/parsing"
	"sdsyslog/internal/queue/mpmc"
	"sdsyslog/pkg/crypto/registry"
	"sdsyslog/pkg/protocol"
)

// Creates new instance manager
func (config *ManagerConfig) NewManager(ctx context.Context, outbox, priorityOutbox *mpmc.Queue[[]byte]) (new *Manager, err error) {
	// Double check queues - should never get past build
	if outbox == nil {
		err = fmt.Errorf("assembler manager received empty outbox queue variable")
		return
	}
	if priorityOutbox == nil {
		err = fmt.Errorf("assembler manager received empty priority outbox queue variable")
		return
	}

	// Add log context
	ctx = logctx.AppendCtxTag(ctx, logctx.NSmPack)
	defer func() { ctx = logctx.RemoveLastCtxTag(ctx) }()

	config.HostID, err = random.FourByte()
	if err != nil {
		err = fmt.Errorf("failed to generate new unique host identifier: %w", err)
		return
	}

	config.MaxPayloadSize, err = network.FindSendingMaxUDPPayload(config.DestinationIP)
	if err != nil {
		err = fmt.Errorf("failed to find max payload size: %w", err)
		return
	}
	if config.OverrideMaxPayloadSize != 0 {
		config.MaxPayloadSize = config.OverrideMaxPayloadSize
	}

	err = config.validate()
	if err != nil {
		err = fmt.Errorf("invalid configuration: %w", err)
		return
	}

	inbox, err := mpmc.New[*protocol.Message](logctx.GetTagList(ctx),
		parsing.ToUint64(config.QueueCapacity),
		global.MinValue(config.QueueCapacity),
		global.MaxValue(config.QueueCapacity))
	if err != nil {
		return
	}

	// Priority inbox: heartbeats and internal logs bypass the regular lane
	priorityInbox, err := mpmc.New[*protocol.Message](logctx.GetTagList(ctx),
		parsing.ToUint64(config.QueueCapacity),
		global.MinValue(config.QueueCapacity),
		global.MaxValue(config.QueueCapacity))
	if err != nil {
		return
	}

	startInstances := make([]*Instance, 0, config.InstanceCount.Load())

	new = &Manager{
		Config:           config,
		InQueue:          inbox,
		PriorityInQueue:  priorityInbox,
		outQueue:         outbox,
		priorityOutQueue: priorityOutbox,
		ctx:              ctx,
	}

	var validName bool
	new.Config.cryptoSuiteID, validName = registry.SuiteNameToID(config.CryptoSuiteName)
	if !validName {
		err = fmt.Errorf("invalid crypto suite name %s", config.CryptoSuiteName)
		return
	}

	new.Config.sigSuiteID, validName = registry.SignatureNameToID(config.SigSuiteName)
	if !validName {
		err = fmt.Errorf("invalid signature suite name %s", config.SigSuiteName)
		return
	}

	new.Instances.Store(&startInstances)
	return
}

// Checks manager configuration for invalid/missing values
func (config *ManagerConfig) validate() (err error) {
	if config.QueueCapacity == 0 {
		err = fmt.Errorf("empty MinQueueCapacity")
	}
	if config.InstanceCount.Load() == 0 {
		err = fmt.Errorf("empty MinQueueCapacity")
	}
	if config.DestinationIP == "" {
		err = fmt.Errorf("empty destination ip")
	}
	if config.HostID == 0 {
		err = fmt.Errorf("empty host id")
	}
	if config.MaxPayloadSize == 0 {
		err = fmt.Errorf("empty max payload size")
	}
	if config.CryptoSuiteName == "" {
		err = fmt.Errorf("uninitialized crypto suite name")
	}
	if config.SigSuiteName == "" {
		err = fmt.Errorf("uninitialized signature suite name")
	}
	if config.ThrottlingEnabled {
		if config.OutputThrottlingThreshold == 0 {
			err = fmt.Errorf("uninitialized output throttling threshold")
		}
		if config.OutputThrottlingTime == 0 {
			err = fmt.Errorf("uninitialized output throttling time")
		}
	}

	return
}
