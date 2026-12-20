package output

import (
	"context"
	"net"
	"sdsyslog/internal/queue/mpmc"
	"sync"
	"sync/atomic"
	"time"
)

type ManagerConfig struct {
	QueueCapacity int           // Minimum queue size (also starting size)
	InstanceCount atomic.Uint32 // Number of instances
	SourceAddress *net.UDPAddr  // Source listen address
	DestAddress   *net.UDPAddr

	RateLimitEnabled          bool // Token-bucket pacing on the standard queue
	RateLimitPacketsPerSecond int  // Regular-lane packets per second
	RateLimitBurstPackets     int  // Token bucket burst capacity
}

type Manager struct {
	Config          *ManagerConfig
	Instances       atomic.Pointer[[]*Instance] // Existing running instances
	InQueue         *mpmc.Queue[[]byte]         // Shared inbox for all workers
	PriorityInQueue *mpmc.Queue[[]byte]         // Priority inbox for all workers
	outDest         *net.UDPConn                // Destination for all workers
	rateLimiter     *TokenBucket                // Nil when rate limiting disabled
	ctx             context.Context
}

type Instance struct {
	inbox         *mpmc.Queue[[]byte]
	priorityInbox *mpmc.Queue[[]byte]
	conn          *net.UDPConn
	rateLimiter   *TokenBucket // Nil when rate limiting disabled
	Metrics       MetricStorage

	ctx    context.Context
	wg     sync.WaitGroup     // Waiter for instance
	cancel context.CancelFunc // Stop instance
}

// Refills tokens at rate, capped at burst. Starts full.
type TokenBucket struct {
	mutex  sync.Mutex
	rate   float64   // tokens per second
	burst  float64   // maximum tokens
	tokens float64   // tokens currently available
	last   time.Time // time of last refill
}
