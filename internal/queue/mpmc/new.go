// Multi-producer Multi-Consumer lock-free ring buffer queue with power-of-two capacity
package mpmc

import (
	"fmt"
	"sdsyslog/internal/global"
	"sdsyslog/internal/logctx"
	"sync/atomic"
)

// Creates a new queue
func New[valueType any](
	namespace []string,
	initialCapacity uint64,
	minCapacity global.MinValue,
	maxCapacity global.MaxValue) (new *Queue[valueType], err error) {
	qInst, err := newQueueInst[valueType](namespace, initialCapacity)
	if err != nil {
		return
	}

	// Setup container where both pointers are to the same queue (initially)
	new = &Queue[valueType]{}
	new.ActiveRead.Store(qInst)
	new.ActiveWrite.Store(qInst)
	new.migrateCh.Store(make(chan struct{}, 1))
	new.minimumSize = minCapacity
	new.maximumSize = maxCapacity

	return
}

// Creates new queue instance (no container A/B - Write/Read)
func newQueueInst[T any](namespace []string, capacity uint64) (new *QueueInst[T], err error) {
	if (capacity & (capacity - 1)) != 0 {
		err = fmt.Errorf("capacity must be a power of two")
		return
	}
	if capacity < 2 {
		err = fmt.Errorf("capacity must be greater than or equal to 2")
		return
	}

	buf := make([]cell[T], capacity)
	for i := range capacity {
		buf[i].seq.Store(i)
	}

	new = &QueueInst[T]{
		Namespace: append(namespace, logctx.NSQueue),
		Size:      int(capacity), //nolint:gosec // G115: capacity bounded by min/max config values
		mask:      atomic.Uint64{},
		buf:       buf,
		notEmpty:  make(chan struct{}, 1),
		Metrics:   &MetricStorage{},
	}
	new.mask.Store(capacity - 1)
	new.Metrics.Capacity.Store(capacity)
	return
}

// Resync's depth metric for queue
func (queue *QueueInst[T]) ResyncDepthMetric() {
	head := queue.head.Load()
	tail := queue.tail.Load()
	queue.Metrics.Depth.Store(tail - head)
}
