package endpoint

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

func TestReadLaneDuringRealCommandWithProgressExpiryCancellationAndNoReplay(t *testing.T) {
	dir := t.TempDir()
	journal, jobs, err := openJournal(filepath.Join(dir, "journal"), 0)
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{config: protocol.Config{StateDir: dir, DeviceID: "fixture", Route: "native", Profile: "test", Capabilities: []string{"exec", "files.read", "files.list", "files.stat", "files.write"}}, journal: journal, jobs: jobs, changed: make(chan struct{}, 1), wake: make(chan struct{}, 1), fatal: make(chan error, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.work(ctx) }()
	defer func() { cancel(); <-done }()
	job := func(id, op string, ttl time.Duration) protocol.Job {
		req := helperRequest("scheduled")
		req.Version = protocol.Version
		req.RequestID = id
		req.DeviceID = "fixture"
		req.Route = "native"
		req.Profile = "test"
		req.Operation = op
		req.TimeoutMS = 15000
		req.Env["TENDRIL_TEST_LEDGER"] = filepath.Join(dir, id+".ledger")
		req.Env["TENDRIL_TEST_RELEASE"] = filepath.Join(dir, id+".release")
		if op != "exec" {
			req.Executable = ""
			req.Args = nil
			req.Env = nil
			req.Path = dir
		}
		return protocol.Job{ID: id, Digest: protocol.Digest(req), Request: req, State: "queued", Created: time.Now().UTC(), Expires: time.Now().Add(ttl)}
	}
	wait := func(id string, check func(protocol.Job) bool) protocol.Job {
		t.Helper()
		limit := time.Now().Add(8 * time.Second)
		for time.Now().Before(limit) {
			r.mu.Lock()
			j := r.jobs[id]
			r.mu.Unlock()
			if check(j) {
				return j
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("job %s did not reach expected state", id)
		return protocol.Job{}
	}
	accept := func(j protocol.Job) {
		t.Helper()
		if _, err := r.accept(j); err != nil {
			t.Fatal(err)
		}
	}
	first := job("first", "exec", time.Minute)
	accept(first)
	wait("first", func(j protocol.Job) bool { return j.State == "running" })
	second := job("second", "exec", time.Minute)
	accept(second)
	expiring := job("expiry", "exec", 150*time.Millisecond)
	accept(expiring)
	read := job("read", "files.list", time.Minute)
	accept(read)
	readResult := wait("read", func(j protocol.Job) bool { return j.State == "succeeded" })
	if readResult.StartedAt.IsZero() || readResult.FinishedAt.IsZero() {
		t.Fatal("read timings missing")
	}
	r.mu.Lock()
	a, b := r.jobs["first"], r.jobs["second"]
	r.mu.Unlock()
	if a.State != "running" || b.State != "accepted" {
		t.Fatal("read blocked or second command ran concurrently")
	}
	wait("expiry", func(j protocol.Job) bool { return j.State == "expired" })
	wait("first", func(j protocol.Job) bool {
		return j.State == "running" && strings.Contains(string(j.Result.Stdout), "started-before-completion")
	})
	accept(first) // Delivery replay must return the retained running job.
	drain, _ := json.Marshal(updatecontrol.Request{Nonce: strings.Repeat("a", 32), Expires: time.Now().Add(time.Minute)})
	os.WriteFile(updatecontrol.RequestPath(dir), drain, 0600)
	if r.updateReady() {
		t.Fatal("updater drained while command was running")
	}
	if err := r.cancelJob("first"); err != nil {
		t.Fatal(err)
	}
	stopped := wait("first", func(j protocol.Job) bool { return j.State == "cancelled" })
	if !strings.Contains(stopped.Result.Termination, "observed stopped") {
		t.Fatal("cancellation not observed")
	}
	startedSecond := wait("second", func(j protocol.Job) bool { return j.State == "running" })
	if startedSecond.StartedAt.Before(stopped.FinishedAt) {
		t.Fatal("command order changed")
	}
	os.WriteFile(filepath.Join(dir, "second.release"), []byte("release"), 0600)
	wait("second", func(j protocol.Job) bool { return j.State == "succeeded" })
	for _, id := range []string{"first", "second"} {
		data, err := os.ReadFile(filepath.Join(dir, id+".ledger"))
		if err != nil || string(data) != "once\n" {
			t.Fatal("execution repeated or missing", id)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "expiry.ledger")); !os.IsNotExist(err) {
		t.Fatal("expired queued command ran")
	}
	_, recovered, err := openJournal(filepath.Join(dir, "journal"), 0)
	if err != nil || recovered["first"].StartedAt.IsZero() || recovered["second"].State != "succeeded" {
		t.Fatal("journal did not preserve observed result and timings")
	}
}
