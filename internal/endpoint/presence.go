package endpoint

import (
	"context"
	"encoding/json"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

// The operator creates a separate, read-only-for-desktop-users directory.
// This snapshot never includes keys, hostnames, paths, IDs, or job contents.
func (r *runner) publishPresence(state string) error {
	path := r.config.PresenceFile
	if path == "" {
		return nil
	}
	build := buildinfo.Current(protocol.BuildVersion)
	s := presenceinfo.Status{PID: os.Getpid(), Build: &build, Role: "Endpoint", State: state, Route: r.config.Route, Profile: r.config.Profile, Version: protocol.BuildVersion, Updated: time.Now().UTC()}
	r.mu.Lock()
	if state == "Connecting" && r.replay != nil {
		progress := r.replay.progress
		s.Replay = &progress
	}
	for _, j := range r.jobs {
		if !protocol.Terminal(j.State) {
			s.ActiveJobs++
		}
	}
	r.mu.Unlock()
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".presence-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Chmod(0644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (r *runner) setPresenceConnected(connected bool) {
	r.presenceConnected.Store(connected)
	select {
	case r.presenceChanged <- struct{}{}:
	default:
	}
}

func (r *runner) presenceLoop(ctx context.Context) {
	if r.config.PresenceFile == "" {
		return
	}
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	failed := false
	for {
		state := "Connecting"
		if r.presenceConnected.Load() {
			state = "Connected"
		}
		if r.updating.Load() {
			state = "Updating"
		}
		if ctx.Err() != nil {
			state = "Stopped"
		}
		if err := r.publishPresence(state); err != nil && !failed {
			log.Print("local presence snapshot unavailable; check the configured status directory")
			failed = true
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
		case <-r.presenceChanged:
		case <-tick.C:
		}
	}
}
