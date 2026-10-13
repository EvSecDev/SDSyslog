package scaling

import (
	"sdsyslog/internal/receiver/shared"
	"time"
)

type mode int

type Instance struct {
	PollInterval time.Duration
	Managers     shared.Managers

	lastListenerScale  time.Time
	lastProcessorScale time.Time
	lastAssemblerScale time.Time
	lastTimeoutScale   time.Time

	lastListenerBusyNs  uint64
	lastListenerCheckAt time.Time
}
