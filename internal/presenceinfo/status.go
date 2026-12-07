// Package presenceinfo contains the deliberately small, non-secret desktop status view.
package presenceinfo

import (
	"encoding/json"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"io"
	"os"
	"time"
)

type Status struct {
	PID        int             `json:"pid,omitempty"`
	Build      *buildinfo.Info `json:"build,omitempty"`
	Role       string          `json:"role"`
	State      string          `json:"state"`
	Route      string          `json:"route,omitempty"`
	Profile    string          `json:"profile,omitempty"`
	Version    string          `json:"version,omitempty"`
	Updated    time.Time       `json:"updated,omitempty"`
	ActiveJobs int             `json:"active_jobs"`
	Replay     *ReplayProgress `json:"journal_replay,omitempty"`
}

// ReplayProgress counts distinct retained records acknowledged on the current
// authenticated stream. It contains no job IDs or result data.
type ReplayProgress struct {
	Acknowledged int `json:"acknowledged"`
	Total        int `json:"total"`
}

func Read(path string) Status {
	s := Status{Role: "Endpoint", State: "Status unavailable"}
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	if json.NewDecoder(io.LimitReader(f, 8192)).Decode(&s) != nil {
		return Status{Role: "Endpoint", State: "Invalid status"}
	}
	if s.Updated.IsZero() || time.Since(s.Updated) > 35*time.Second || time.Until(s.Updated) > time.Minute {
		s.State = "Not reporting"
	}
	return s
}
