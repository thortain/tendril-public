package autoupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

type supervisionFixture struct{ Mode, Presence, Launches string }

func TestMain(m *testing.M) {
	if os.Getenv("TENDRIL_SUPERVISION_FIXTURE") == "1" && len(os.Args) == 2 && os.Args[1] == "-build-info" {
		fmt.Print(`{"version":"fixture","os":"windows","arch":"amd64"}`)
		return
	}
	if os.Getenv("TENDRIL_SUPERVISION_FIXTURE") == "1" && len(os.Args) == 3 && os.Args[1] == "-config" {
		var f supervisionFixture
		b, err := os.ReadFile(os.Args[2])
		if err != nil || json.Unmarshal(b, &f) != nil {
			os.Exit(11)
		}
		old, _ := os.ReadFile(f.Launches)
		n := len(strings.Fields(string(old)))
		out, err := os.OpenFile(f.Launches, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(12)
		}
		fmt.Fprintln(out, os.Getpid())
		out.Close()
		if n == 0 && f.Mode == "crash" {
			os.Exit(7)
		}
		for {
			if err := writeJSON(f.Presence, presenceinfo.Status{PID: os.Getpid(), Updated: time.Now().UTC(), State: "Connecting", ActiveJobs: 1}); err != nil {
				os.Exit(13)
			}
			if n == 0 && f.Mode == "stall" {
				for {
					time.Sleep(time.Second)
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	os.Exit(m.Run())
}

func TestSupervisorRecoversOwnedCrashAndStalledHeartbeat(t *testing.T) {
	if testing.Short() {
		t.Skip("real child process recovery drill")
	}
	for _, mode := range []string{"crash", "stall"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("TENDRIL_SUPERVISION_FIXTURE", "1")
			dir := t.TempDir()
			fixture := supervisionFixture{Mode: mode, Presence: filepath.Join(dir, "presence.json"), Launches: filepath.Join(dir, "launches")}
			config := filepath.Join(dir, "fixture.json")
			if err := writeJSON(config, fixture); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			c := Config{Binary: exe, EndpointConfig: config, StateDir: filepath.Join(dir, "updater"), ManualOnly: true, IntervalSeconds: 900}
			c.endpoint.StateDir = filepath.Join(dir, "endpoint")
			c.endpoint.PresenceFile = fixture.Presence
			for _, path := range []string{c.StateDir, c.endpoint.StateDir} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			retained := filepath.Join(c.endpoint.StateDir, "retained-evidence")
			os.WriteFile(retained, []byte("original request identity"), 0600)
			ctx, cancel := context.WithTimeout(context.Background(), 115*time.Second)
			done := make(chan error, 1)
			go func() { done <- Run(ctx, c) }()
			defer func() {
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			for {
				b, _ := os.ReadFile(fixture.Launches)
				ids := strings.Fields(string(b))
				if len(ids) >= 2 {
					if len(ids) != 2 || ids[0] == ids[1] {
						t.Fatal("unexpected restart count")
					}
					pid, _ := strconv.Atoi(ids[1])
					p := presenceinfo.Read(fixture.Presence)
					if p.PID != pid {
						time.Sleep(20 * time.Millisecond)
						continue
					}
					var h protocol.SupervisorHealth
					b, err = os.ReadFile(filepath.Join(c.StateDir, "recovery.json"))
					if err != nil || json.Unmarshal(b, &h) != nil {
						t.Fatal("recovery receipt missing")
					}
					want := "process_exit"
					if mode == "stall" {
						want = "heartbeat_stalled"
					}
					if h.Attempts != 1 || h.Reason != want {
						t.Fatalf("receipt %+v", h)
					}
					b, _ = os.ReadFile(retained)
					if string(b) != "original request identity" {
						t.Fatal("retained state changed")
					}
					return
				}
				select {
				case <-ctx.Done():
					t.Fatal("recovery did not finish")
				case <-time.After(100 * time.Millisecond):
				}
			}
		})
	}
}
