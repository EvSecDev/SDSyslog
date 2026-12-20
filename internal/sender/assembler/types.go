package assembler

import (
	"context"
	"sdsyslog/internal/queue/mpmc"
	"sdsyslog/pkg/protocol"
	"sync"
	"sync/atomic"
	"time"
)

type ManagerConfig struct {
	QueueCapacity             int           // Minimum queue size (also starting size)
	InstanceCount             atomic.Uint32 // Maximum number of instances at any one time
	HostID                    int           // ID for all sent messages
	DestinationIP             string        // Destination address for output
	OverrideMaxPayloadSize    int           // Use supplied maximum payload size
	MaxPayloadSize            int           // Maximum payload size for configured destination
	CryptoSuiteName           string
	SigSuiteName              string
	cryptoSuiteID             uint8
	sigSuiteID                uint8
	ThrottlingEnabled         bool
	OutputThrottlingThreshold int           // Minimum number of fragments for a message to start throttling
	OutputThrottlingTime      time.Duration // Sleep between each fragment (packet) when throttling
}

type Manager struct {
	Config           *ManagerConfig                 // Configuration Values
	Instances        atomic.Pointer[[]*Instance]    // Individual output workers
	InQueue          *mpmc.Queue[*protocol.Message] // Messages from source processors
	PriorityInQueue  *mpmc.Queue[*protocol.Message] // Priority messages from processors
	outQueue         *mpmc.Queue[[]byte]            // Queued packets to be sent
	priorityOutQueue *mpmc.Queue[[]byte]            // Priority queued packets to be sent
	ctx              context.Context
}

type Instance struct {
	inbox          *mpmc.Queue[*protocol.Message] // messages from processors
	priorityInbox  *mpmc.Queue[*protocol.Message] // priority messages from processors
	outbox         *mpmc.Queue[[]byte]            // fragments for sender
	priorityOutbox *mpmc.Queue[[]byte]            // priority fragments for sender
	Metrics        MetricStorage

	cryptoSuiteID  uint8
	sigSuiteID     uint8
	hostID         int // ID for all sent messages
	maxPayloadSize int // maximum payload size for configured destination

	throttlingEnabled         bool
	outputThrottlingThreshold int
	outputThrottlingTime      time.Duration

	ctx    context.Context
	wg     sync.WaitGroup     // Waiter for instance
	cancel context.CancelFunc // Stop instance
}
