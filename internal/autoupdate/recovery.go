package autoupdate

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func (c Config) recoveryAdvertised() bool {
	if !c.AllowStalledRecovery || runtime.GOOS != "linux" || c.endpoint.Route != "native" {
		return false
	}
	p := presenceinfo.Read(c.endpoint.PresenceFile)
	if p.PID <= 0 || p.Updated.IsZero() || time.Since(p.Updated) < 90*time.Second {
		return false
	}
	return c.recoveryJournalSafe() == nil
}

// Read-only admission: never delete, compact or reset request evidence. The
// caller freezes the sole owned process before the authoritative check, then
// rechecks under the state lock after stopping it and before replacement.
func (c Config) recoveryJournalSafe() error {
	blocked := errors.New("UPDATE_RECOVERY_BLOCKED: unfinished or invalid retained evidence")
	dir := filepath.Join(c.endpoint.StateDir, "journal")
	if real, err := filepath.EvalSymlinks(dir); err != nil || !samePath(real, dir) {
		return blocked
	}
	directory, e := os.Open(dir)
	if e != nil {
		return blocked
	}
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(256)
		if readErr != nil && readErr != io.EOF {
			return blocked
		}
		for _, entry := range entries {
			info, e := entry.Info()
			if e != nil || !info.Mode().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") || info.Size() > 4<<20 {
				return blocked
			}
			b, e := os.ReadFile(filepath.Join(dir, entry.Name()))
			if e != nil {
				return blocked
			}
			var j protocol.Job
			if json.Unmarshal(b, &j) != nil || j.ID == "" || fmt.Sprintf("%x.json", sha256.Sum256([]byte(j.ID))) != entry.Name() || j.Seq == 0 || j.AckSeq != j.Seq || !protocol.Terminal(j.State) || j.State == "outcome_unknown" || j.Supervisor || j.Digest != protocol.Digest(j.Request) || (j.HistoryPruned && protocol.ValidateResultReceipt(j) != nil) {
				return blocked
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	entries, e := os.ReadDir(filepath.Join(c.endpoint.StateDir, "transfers"))
	if e != nil && !os.IsNotExist(e) {
		return blocked
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
			return blocked
		}
		b, e := os.ReadFile(filepath.Join(c.endpoint.StateDir, "transfers", entry.Name()))
		if e != nil {
			return blocked
		}
		var record struct {
			Transfer protocol.Transfer `json:"transfer"`
		}
		if json.Unmarshal(b, &record) != nil {
			return blocked
		}
		switch record.Transfer.State {
		case "succeeded", "cancelled", "expired", "failed", "aborted":
		default:
			return blocked
		}
	}
	return nil
}
