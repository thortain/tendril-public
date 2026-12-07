package endpoint

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

var errUpdateDrain = errors.New("endpoint drained for update")

// Called only in the stream receive loop. No new job/session/transfer can be
// accepted between the idle check and stream disconnect. Unknown outcomes and
// unacknowledged results deliberately block automatic replacement.
func (r *runner) updateReady() bool {
	if _, ok := updatecontrol.Read(r.config.StateDir); !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sessions) > 0 || len(r.running) > 0 {
		return false
	}
	for _, j := range r.jobs {
		if !protocol.Terminal(j.State) || j.State == "outcome_unknown" || j.AckSeq < j.Seq {
			return false
		}
	}
	dir, e := os.Open(r.transferDir())
	if os.IsNotExist(e) {
		return true
	}
	if e != nil {
		return false
	}
	defer dir.Close()
	for {
		entries, readErr := dir.ReadDir(256)
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			var tm transferMeta
			b, e := os.ReadFile(filepath.Join(r.transferDir(), entry.Name()))
			if e != nil || json.Unmarshal(b, &tm) != nil {
				return false
			}
			switch tm.Transfer.State {
			case "succeeded", "cancelled", "expired", "failed":
			default:
				if tm.Transfer.Expires.After(time.Now()) {
					return false
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return false
		}
	}
	return true
}

// The stream is closed before publishing readiness. The request expires so a
// crashed updater cannot leave the endpoint disconnected forever.
func (r *runner) waitForUpdater(ctx context.Context) {
	req, ok := updatecontrol.Read(r.config.StateDir)
	if !ok {
		return
	}
	r.updating.Store(true)
	defer r.updating.Store(false)
	b, _ := json.Marshal(updatecontrol.Ready{Nonce: req.Nonce, PID: os.Getpid(), Updated: time.Now().UTC()})
	if atomicWrite(updatecontrol.ReadyPath(r.config.StateDir), b, 0600) != nil {
		return
	}
	defer os.Remove(updatecontrol.ReadyPath(r.config.StateDir))
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			current, ok := updatecontrol.Read(r.config.StateDir)
			if !ok || current.Nonce != req.Nonce {
				return
			}
		}
	}
}

// updaterStatus is deliberately restricted to a short-lived, non-secret export.
func (r *runner) updaterStatus() *protocol.UpdaterStatus {
	if r.config.Route == "adb" {
		return nil
	}
	b, err := os.ReadFile(updatecontrol.StatusPath(r.config.StateDir))
	var status protocol.UpdaterStatus
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &status) != nil || time.Since(status.Updated) < 0 || time.Since(status.Updated) > 20*time.Second {
		return nil
	}
	return protocol.SafeUpdaterStatus(&status)
}
