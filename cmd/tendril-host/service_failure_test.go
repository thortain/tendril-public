package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStartupFailureIsRecordedWithItsReason(t *testing.T) {
	var buf bytes.Buffer
	e := writeStartupFailure(&buf, time.Date(2026, 11, 1, 3, 4, 5, 0, time.UTC),
		errors.New(`bind 172.16.0.5:9443: only one usage of each socket address`))
	if e != nil {
		t.Fatal(e)
	}
	got := buf.String()
	if !strings.Contains(got, "bind 172.16.0.5:9443") {
		t.Fatalf("sink lost the originating error: %q", got)
	}
	if !strings.Contains(got, "2026-11-01T03:04:05Z") {
		t.Fatalf("sink is not timestamped in UTC: %q", got)
	}
}

func TestAnOrdinaryStopWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	if e := writeStartupFailure(&buf, time.Unix(0, 0).UTC(), nil); e != nil {
		t.Fatal(e)
	}
	if buf.Len() != 0 {
		t.Fatalf("a clean stop was written as a failure: %q", buf.String())
	}
}

func TestStartupFailureSinkIsBounded(t *testing.T) {
	long := strings.Repeat("x", failureSinkLimit*3)
	var buf bytes.Buffer
	if e := writeStartupFailure(&buf, time.Unix(0, 0).UTC(), errors.New(long)); e != nil {
		t.Fatal(e)
	}
	if buf.Len() > failureSinkLimit {
		t.Fatalf("sink wrote %d bytes, bound is %d", buf.Len(), failureSinkLimit)
	}
}

func TestFailureSinkSitsBesideItsConfigAndNeverReplacesIt(t *testing.T) {
	cfg := filepath.Join("C:", "ProgramData", "Tendril", "host.json")
	p := failureSinkPath(cfg)
	if p == cfg {
		t.Fatalf("the sink would overwrite the operator config: %q", p)
	}
	if filepath.Dir(p) != filepath.Dir(cfg) {
		t.Fatalf("sink %q is not beside the config it belongs to", p)
	}
	if !strings.HasSuffix(p, ".log") {
		t.Fatalf("sink %q does not read as a log", p)
	}
}

func TestWaitReadyOnlyClaimsStartedWhenTheListenerIsReady(t *testing.T) {
	ready := make(chan struct{})
	done := make(chan error, 1)
	if started, e := waitReady(ready, done, 5*time.Millisecond); started || e != nil {
		t.Fatalf("timeout case: started=%v err=%v, want false/<nil>", started, e)
	}
	close(ready)
	if started, e := waitReady(ready, done, time.Second); !started || e != nil {
		t.Fatalf("ready case: started=%v err=%v, want true/<nil>", started, e)
	}
}

func TestWaitReadySurfacesAStartupFailureAsAnError(t *testing.T) {
	ready := make(chan struct{})
	done := make(chan error, 1)
	done <- errors.New(`bind 172.16.0.5:9443: only one usage of each socket address`)
	started, e := waitReady(ready, done, time.Second)
	if started {
		t.Fatal("a failed run was reported as started")
	}
	if e == nil || !strings.Contains(e.Error(), "only one usage") {
		t.Fatalf("startup error lost: %v", e)
	}
}

func TestReadinessTimeoutHasItsOwnNamedError(t *testing.T) {
	if !strings.Contains(readinessError().Error(), "readiness timeout") {
		t.Fatalf("timeout is not named as a timeout: %v", readinessError())
	}
}

func TestStartupFailureLogRotatesAcrossRecoveryAttempts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failure.log")
	for i := 0; i < 40; i++ {
		if err := appendStartupFailure(path, time.Now(), errors.New(strings.Repeat("x", 4000))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{path, path + ".1"} {
		info, err := os.Stat(name)
		if err != nil || info.Size() > failureLogLimit {
			t.Fatalf("unbounded failure history: %v %v", info, err)
		}
	}
}
