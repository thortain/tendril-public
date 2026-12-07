package autoupdate

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
)

func TestLivenessIgnoresNetworkAndLongJobs(t *testing.T) {
	start := time.Now()
	var w livenessWatch
	for n := 1; n <= 3600; n += 10 {
		now := start.Add(time.Duration(n) * time.Second)
		state, stalled := w.observe(presenceinfo.Status{PID: 1, Updated: now, State: "Connecting", ActiveJobs: 1}, 1, start, now)
		if stalled || state != "connecting" {
			t.Fatalf("healthy disconnected job restarted: %s", state)
		}
	}
}

func TestLivenessRequiresOwnedFreshProgressAndToleratesResume(t *testing.T) {
	start := time.Now()
	var w livenessWatch
	for _, report := range []presenceinfo.Status{
		{}, {PID: 2, Updated: start.Add(time.Second)}, {PID: 1, Updated: start.Add(-time.Second)}, {PID: 1, Updated: start.Add(time.Hour)},
	} {
		state, kill := w.observe(report, 1, start, start.Add(time.Second))
		if kill || state != "starting" {
			t.Fatal("unverified status armed watchdog")
		}
	}
	s := presenceinfo.Status{PID: 1, Updated: start.Add(time.Second), State: "Connected"}
	w.observe(s, 1, start, start.Add(time.Second))
	for n := 2; n <= 91; n++ {
		_, kill := w.observe(s, 1, start, start.Add(time.Duration(n)*time.Second))
		if kill != (n == 91) {
			t.Fatalf("stale heartbeat at %d: %v", n, kill)
		}
	}
	if _, kill := w.observe(s, 1, start, start.Add(time.Hour)); kill {
		t.Fatal("resume treated as a crash")
	}
	if state, kill := w.observe(s, 2, start.Add(time.Hour), start.Add(time.Hour)); kill || state != "starting" {
		t.Fatal("reused prior child heartbeat")
	}
}

func TestCrashBackoffIsBoundedAndShutdownCancels(t *testing.T) {
	var b restartBackoff
	for _, want := range []time.Duration{5, 10, 20, 40, 60, 60, 60} {
		if got := b.next(); got != want*time.Second {
			t.Fatalf("delay %v", got)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan bool, 1)
		go func() { done <- waitRecovery(ctx, time.Minute) }()
		synctest.Wait()
		cancel()
		if <-done {
			t.Fatal("cancel launched a retry")
		}
	})
}
