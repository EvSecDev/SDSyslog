package sender

import "time"

const (
	ShutdownTimeout          time.Duration = 5 * time.Second
	journalStateSaveInterval time.Duration = 1 * time.Hour

	defaultOutputWorkers    int = 2
	defaultAssemblerWorkers int = 2

	DefaultOutputThrottlingThreshold int           = 25                    // Number of fragments for a message
	DefaultOutputThrottlingTime      time.Duration = 50 * time.Microsecond // Sleep between each fragment (packet)
	DefaultRateLimitPacketsPerSecond int           = 5000                  // Standard log packets per second max (excludes internal logs+heartbeats)
	DefaultRateLimitBurstPackets     int           = 500                   // Token bucket burst capacity
)
