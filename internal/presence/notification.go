package presence

import (
	"context"
	"time"
)

// A temporarily unavailable notification provider must not kill the companion
// or its dashboard. Retry with bounded backoff and report only state changes.
func maintainNotification(ctx context.Context, refresh, retry time.Duration, publish func(context.Context) error, report func(bool)) {
	delay := retry
	unavailable := false
	for ctx.Err() == nil {
		err := publish(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := refresh
		if err != nil {
			if !unavailable {
				report(false)
			}
			unavailable = true
			wait = delay
			delay *= 2
			if delay > refresh {
				delay = refresh
			}
		} else {
			if unavailable {
				report(true)
			}
			unavailable = false
			delay = retry
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
