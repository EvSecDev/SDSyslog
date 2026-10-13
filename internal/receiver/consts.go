package receiver

import (
	"sdsyslog/internal/global"
	"time"
)

const (
	DefaultReplayWindow         time.Duration = 10 * time.Minute
	DefaultPastValidityWindow   time.Duration = 12 * time.Hour
	DefaultFutureValidityWindow time.Duration = 4 * time.Hour
	DefaultSocketDir            string        = global.DefaultStateDir + "/ipc"
	ShutdownTimeout             time.Duration = 20 * time.Second

	// Scaling triggers
	ScalingPollInterval   time.Duration = 100 * time.Microsecond // How often scaler polls worker metrics *when active*
	PacketsPerSecondScale int           = 1000                   // Default threshold for waking up scaler in packets per second
	PPSMeasureInterval    int           = 100                    // Default number of packets to calculate PPS at

	// Span of time where consecutive and total output failures are considered fatal and program exits
	DefaultOutputFailureDuration time.Duration = 10 * time.Minute

	PinedKeysReqSeparator string = "|"
)
