package autoupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/presenceinfo"
)

func TestHealthyDuringSlowJournalReplay(t *testing.T) {
	for _, complete := range []bool{true, false} {
		name := "stalled"
		if complete {
			name = "connected"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				var c Config
				c.endpoint.PresenceFile = filepath.Join(dir, "presence.json")
				process, err := os.FindProcess(os.Getpid())
				if err != nil {
					t.Fatal(err)
				}
				defer process.Release()
				ch := &child{cmd: &exec.Cmd{Process: process}, done: make(chan error), started: time.Now()}
				build := buildinfo.Info{Version: "1.2.3", Commit: "verified-commit"}
				report := presenceinfo.Status{PID: process.Pid, Build: &build, State: "Connecting", Replay: &presenceinfo.ReplayProgress{Total: 5000}}
				done := make(chan error, 1)
				go func() { done <- c.healthy(context.Background(), ch, build) }()
				for _, count := range []int{1000, 2000, 3000} {
					time.Sleep(30 * time.Second)
					report.Updated, report.Replay.Acknowledged = time.Now(), count
					if err := writeJSON(c.endpoint.PresenceFile, report); err != nil {
						t.Fatal(err)
					}
				}
				if complete {
					report.Updated, report.State = time.Now(), "Connected"
					if err := writeJSON(c.endpoint.PresenceFile, report); err != nil {
						t.Fatal(err)
					}
				}
				err = <-done
				if (err == nil) != complete {
					t.Fatalf("complete=%v, reconnect result %v", complete, err)
				}
				if !complete && time.Since(report.Updated) != reconnectIdleTimeout {
					t.Fatal("stalled replay did not expire at its last progress deadline")
				}
			})
		})
	}
}

func TestReconnectWatchRejectsUnverifiedProgress(t *testing.T) {
	started := time.Now()
	now := started.Add(40 * time.Second)
	expected := buildinfo.Info{Version: "1.2.3", Commit: "source"}
	valid := presenceinfo.Status{PID: 7, Build: &expected, State: "Connecting", Updated: now, Replay: &presenceinfo.ReplayProgress{Acknowledged: 3, Total: 10}}
	w := reconnectWatch{deadline: started.Add(time.Minute)}
	if w.observe(valid, 7, started, expected, now) || !w.deadline.Equal(now.Add(time.Minute)) {
		t.Fatal("progress must extend the deadline without satisfying the health check")
	}
	deadline := w.deadline
	next := now.Add(20 * time.Second)
	for _, bad := range []func(*presenceinfo.Status){
		func(s *presenceinfo.Status) { s.PID++ },
		func(s *presenceinfo.Status) { s.Build = nil },
		func(s *presenceinfo.Status) { s.Build = &buildinfo.Info{Version: expected.Version, Commit: "other"} },
		func(s *presenceinfo.Status) {
			s.Build = &buildinfo.Info{Version: expected.Version, Commit: expected.Commit, Modified: true}
		},
		func(s *presenceinfo.Status) { s.Updated = started },
		func(s *presenceinfo.Status) { s.Updated = next.Add(-36 * time.Second) },
		func(s *presenceinfo.Status) { s.Updated = next.Add(time.Second) },
		func(s *presenceinfo.Status) { s.State = "Updating" },
		func(s *presenceinfo.Status) { s.Replay = nil },
		func(s *presenceinfo.Status) { s.Replay.Acknowledged = 3 },
		func(s *presenceinfo.Status) { s.Replay.Acknowledged = 2 },
		func(s *presenceinfo.Status) { s.Replay.Total++ },
		func(s *presenceinfo.Status) { s.Replay.Acknowledged = 11 },
	} {
		s := valid
		s.Updated, s.Replay = next, &presenceinfo.ReplayProgress{Acknowledged: 4, Total: 10}
		bad(&s)
		if w.observe(s, 7, started, expected, next) || !w.deadline.Equal(deadline) || w.acked != 3 {
			t.Fatalf("invalid report advanced the watch: %+v", s)
		}
	}
}
