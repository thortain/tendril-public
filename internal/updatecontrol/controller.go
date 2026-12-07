package updatecontrol

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// The installer grants the desktop operator create access to requests and
// read access to public. Only the independent service writes public receipts.
func ControllerInbox() string {
	base := os.Getenv("ProgramData")
	if runtime.GOOS != "windows" || !filepath.IsAbs(base) {
		return ""
	}
	return filepath.Join(base, "Tendril", "controller-updates")
}
func ControllerID(id string) bool {
	b, e := hex.DecodeString(id)
	return e == nil && len(b) == 16 && hex.EncodeToString(b) == id
}
func ControllerSignalPath(dir string) string { return filepath.Join(dir, "requests", "pending.json") }
func ControllerStatusPath(dir, id string) string {
	if id == "" {
		return filepath.Join(dir, "public", "status.json")
	}
	if !ControllerID(id) {
		return ""
	}
	return filepath.Join(dir, "public", id+".json")
}
func ControllerStatus(dir, id string) (*protocol.UpdaterStatus, error) {
	path := ControllerStatusPath(dir, id)
	if dir == "" || path == "" {
		return nil, errors.New("invalid controller request")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 {
		return nil, errors.New("invalid controller status")
	}
	var s protocol.UpdaterStatus
	if json.Unmarshal(b, &s) != nil || protocol.SafeUpdaterStatus(&s) == nil || !s.Installation || (id != "" && s.AttemptID != id) {
		return nil, errors.New("invalid controller receipt")
	}
	return protocol.SafeUpdaterStatus(&s), nil
}
func RequestControllerUpdate(dir, id string, now time.Time) error {
	if !ControllerID(id) || dir == "" {
		return errors.New("invalid controller request")
	}
	if _, e := ControllerStatus(dir, id); e == nil {
		return nil
	} else if !os.IsNotExist(e) {
		return e
	}
	s, e := ControllerStatus(dir, "")
	if e != nil {
		return e
	}
	if s.AttemptID == id {
		return nil
	}
	if !s.Available || s.State != "ready" || now.Sub(s.Updated) < 0 || now.Sub(s.Updated) > 20*time.Second {
		return errors.New("controller update manager unavailable")
	}
	path := ControllerSignalPath(dir)
	f, e := os.CreateTemp(filepath.Dir(path), ".request-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(Signal{JobID: id, Expires: now.Add(30 * time.Second)})
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if e = os.Link(f.Name(), path); e == nil {
		return nil
	}
	if os.IsExist(e) {
		var old Signal
		if b, readErr := os.ReadFile(path); readErr == nil && len(b) <= 1024 && json.Unmarshal(b, &old) == nil && old.JobID == id {
			return nil
		}
		return errors.New("another controller update request is pending")
	}
	return e
}
