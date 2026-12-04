package scaling

import "time"

const minScaleInterval = 100 * time.Millisecond

const (
	processorQueueScaleUpPct                 = 50
	processorQueueScaleDownPct               = 10
	assemblerBucketScaleUp                   = 80
	assemblerBucketScaleDown                 = 10
	listenerBusyScaleUpPct                   = 60
	listenerBusyScaleDownPct                 = 10
	packetTimeoutScaleUpStep   time.Duration = 100 * time.Millisecond
	packetTimeoutScaleDownStep time.Duration = 20 * time.Millisecond
)

const (
	sleeping mode = iota
	active
	tail
)
