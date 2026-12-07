package autoupdate

import (
	"context"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
)

// This is a local heartbeat deadline, never a command or network deadline.
// The endpoint publishes every ten seconds, including during long jobs and
// disconnection. Arm only after observing this child's own fresh heartbeat:
// loading a large journal must not create an arbitrary startup time limit.
const livenessTimeout = 90 * time.Second
const stableRecoveryWindow = 10 * time.Minute

type livenessWatch struct {
	pid                        int
	started, last, stableSince time.Time
	lastCheck, lastProgress    time.Time
}

func (w *livenessWatch) observe(s presenceinfo.Status, pid int, started, now time.Time) (string, bool) {
	if w.pid != pid || !w.started.Equal(started) {
		*w = livenessWatch{pid: pid, started: started}
	}
	// Resume after sleep or a long update transaction gets a new observation
	// window. Wall-clock changes and an unscheduled supervisor are not proof
	// that its endpoint failed.
	if !w.lastCheck.IsZero() && now.Sub(w.lastCheck) > 30*time.Second {
		w.lastProgress, w.stableSince = now, time.Time{}
	}
	w.lastCheck = now
	if s.PID == pid && s.Updated.After(started) && !s.Updated.After(now) && now.Sub(s.Updated) <= 35*time.Second && s.Updated.After(w.last) {
		if w.last.IsZero() || s.Updated.Sub(w.last) > 35*time.Second {
			w.stableSince = now
		}
		w.last = s.Updated
		w.lastProgress = now
	}
	if w.last.IsZero() {
		return "starting", false
	}
	if now.Sub(w.lastProgress) >= livenessTimeout {
		return "unresponsive", true
	}
	if now.Sub(w.last) > 35*time.Second {
		return "not_reporting", false
	}
	if s.State == "Connected" {
		return "connected", false
	}
	return "connecting", false
}

type restartBackoff struct{ failures int }

func (b *restartBackoff) next() time.Duration {
	if b.failures < 5 {
		b.failures++
	}
	d := 5 * time.Second * time.Duration(1<<(b.failures-1))
	if d > time.Minute {
		return time.Minute
	}
	return d
}

func waitRecovery(ctx context.Context, delay time.Duration) bool {
	t := time.NewTimer(delay)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
