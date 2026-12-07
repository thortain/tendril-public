package autoupdate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

// attempts is committed before consuming a signal, so a crash cannot replay it.
// Last is a bounded public summary, never a feed, path, key, or raw error.
type attempts struct {
	Consumed []updatecontrol.Signal  `json:"consumed"`
	Last     *protocol.UpdaterStatus `json:"last,omitempty"`
}

func (c Config) attemptsPath() string { return filepath.Join(c.StateDir, "dashboard-attempts.json") }
func (c Config) loadAttempts() (attempts, error) {
	var a attempts
	b, err := os.ReadFile(c.attemptsPath())
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if len(b) > 65536 || json.Unmarshal(b, &a) != nil || len(a.Consumed) > 256 {
		return a, errors.New("invalid dashboard attempt journal")
	}
	if a.Last != nil && protocol.SafeUpdaterStatus(a.Last) == nil {
		return a, errors.New("invalid dashboard attempt status")
	}
	return a, nil
}
func (c Config) saveAttempts(a attempts) error { return writeJSON(c.attemptsPath(), a) }
func (a *attempts) consume(s updatecontrol.Signal, now time.Time) bool {
	active := make([]updatecontrol.Signal, 0, len(a.Consumed)+1)
	seen := false
	for _, prior := range a.Consumed {
		if now.Before(prior.Expires) {
			active = append(active, prior)
			if prior.JobID == s.JobID {
				seen = true
			}
		}
	}
	if seen || len(active) >= 256 {
		return false
	}
	a.Consumed = append(active, s)
	a.Last = &protocol.UpdaterStatus{State: "checking", AttemptID: s.JobID}
	return true
}

func (c Config) recoverAttempts() (attempts, error) {
	a, err := c.loadAttempts()
	if err != nil {
		return a, err
	}
	if a.Last != nil && a.Last.State == "checking" {
		a.Last.State = "ready"
		a.Last.Result = "unknown"
		a.Last.CheckedAt = time.Now().UTC()
		if err = c.saveAttempts(a); err != nil {
			return a, err
		}
	}
	return a, nil
}
