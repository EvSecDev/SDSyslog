// Watches metrics for each pipeline stage to decide whether to add more or less instances within configured bounds
package scaling

import (
	"context"
	"sdsyslog/internal/receiver/shared"
	"time"
)

func New(interval time.Duration, managers shared.Managers) (new *Instance) {
	new = &Instance{
		PollInterval: interval,
		Managers:     managers,
	}
	return
}

func (instance *Instance) Run(ctx context.Context) {
	currentMode := sleeping
	var ticker *time.Ticker
	var tailCh <-chan time.Time
	for {
		switch currentMode {
		case sleeping:
			select {
			case <-instance.Managers.Input.WakeScaler():
				select {
				case <-instance.Managers.Input.WakeScaler():
				default:
				}
				currentMode = active
				ticker = time.NewTicker(instance.PollInterval)
			case <-ctx.Done():
				return
			}
		case active, tail:
			select {
			case <-ticker.C:
				instance.scaleListener(ctx)
				instance.scaleProcessor(ctx)
				instance.Managers.Proc.Inbox.ScaleCapacity(ctx)
				instance.scaleAssembler(ctx)
				instance.scaleTimeouts(ctx)
				instance.Managers.Output.Inbox.ScaleCapacity(ctx)
			case <-instance.Managers.Input.WakeScaler():
				select {
				case <-instance.Managers.Input.WakeScaler():
				default:
				}
				currentMode = active
				tailCh = nil
			case <-instance.Managers.Input.SleepScaler():
				select {
				case <-instance.Managers.Input.SleepScaler():
				default:
				}
				if currentMode == active {
					currentMode = tail
					tailCh = time.After(15 * time.Second)
				}
			case <-tailCh:
				ticker.Stop()
				currentMode = sleeping
				tailCh = nil
			case <-ctx.Done():
				ticker.Stop()
				return
			}
		}
	}
}
