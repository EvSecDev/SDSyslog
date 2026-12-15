package output

import (
	"context"
	"net"
	"sdsyslog/internal/queue/mpmc"
	"sync"
	"sync/atomic"
)

type ManagerConfig struct {
	QueueCapacity int           // Minimum queue size (also starting size)
	InstanceCount atomic.Uint32 // Number of instances
	SourceAddress *net.UDPAddr  // Source listen address
	DestAddress   *net.UDPAddr
}

type Manager struct {
	Config    *ManagerConfig
	Instances atomic.Pointer[[]*Instance] // Existing running instances
	InQueue   *mpmc.Queue[[]byte]         // Shared inbox for all workers
	outDest   *net.UDPConn                // Destination for all workers
	ctx       context.Context
}

type Instance struct {
	inbox   *mpmc.Queue[[]byte]
	conn    *net.UDPConn
	Metrics MetricStorage

	ctx    context.Context
	wg     sync.WaitGroup     // Waiter for instance
	cancel context.CancelFunc // Stop instance
}
