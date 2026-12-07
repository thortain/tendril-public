// Package updatecontrol defines the private, local updater/endpoint handoff.
// Only the account owning the endpoint state directory may write these files.
package updatecontrol

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type Request struct {
	Nonce   string    `json:"nonce"`
	Expires time.Time `json:"expires"`
}
type Ready struct {
	Nonce   string    `json:"nonce"`
	PID     int       `json:"pid"`
	Updated time.Time `json:"updated"`
}

func RequestPath(state string) string { return filepath.Join(state, "update-request.json") }
func ReadyPath(state string) string   { return filepath.Join(state, "update-ready.json") }
func Read(state string) (Request, bool) {
	var r Request
	b, e := os.ReadFile(RequestPath(state))
	if e != nil || len(b) > 1024 || json.Unmarshal(b, &r) != nil {
		return r, false
	}
	now := time.Now()
	return r, regexp.MustCompile("^[0-9a-f]{32}$").MatchString(r.Nonce) && r.Expires.After(now) && r.Expires.Before(now.Add(3*time.Minute))
}

// Signal is an expiring one-shot request keyed by the durable broker job ID.
type Signal struct {
	Recover bool      `json:"recover,omitempty"`
	JobID   string    `json:"job_id"`
	Expires time.Time `json:"expires"`
}

func SignalPath(state string) string { return filepath.Join(state, "update-check.json") }
func StatusPath(state string) string { return filepath.Join(state, "updater-public-status.json") }
