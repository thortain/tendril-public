package endpoint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

func admissionRunner(t *testing.T) *runner {
	t.Helper()
	j, jobs, err := openJournal(t.TempDir(), 720)
	if err != nil {
		t.Fatal(err)
	}
	return &runner{journal: j, jobs: jobs, journalReceipts: true, config: protocol.Config{DeviceID: "d", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}, changed: make(chan struct{}, 1), wake: make(chan struct{}, 1), fatal: make(chan error, 1)}
}

func admissionJob(id string) protocol.Job {
	req := protocol.Request{Version: protocol.Version, RequestID: id, DeviceID: "d", Route: "native", Profile: "operator", Operation: "exec", Executable: "unused", TimeoutMS: 1000}
	return protocol.Job{ID: id, Request: req, Digest: protocol.Digest(req), State: "succeeded", Seq: 3, AckSeq: 3, Updated: time.Now().UTC(), Expires: time.Now().Add(time.Minute), Result: protocol.Result{Stdout: []byte("retained output"), Encoding: "raw-bytes"}}
}

func seedAdmission(t *testing.T, r *runner, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		j := admissionJob(fmt.Sprintf("seed-%04d", i))
		j.Updated = j.Updated.Add(-time.Hour)
		if err := r.journal.save(j); err != nil {
			t.Fatal(err)
		}
		r.jobs[j.ID] = j
	}
}

func TestReplayProgressRequiresSameStreamAndMatchingRecord(t *testing.T) {
	r := admissionRunner(t)
	r.config.PresenceFile = filepath.Join(t.TempDir(), "presence.json")
	seedAdmission(t, r, 3)
	started := time.Now()
	count := 0
	err := r.replayJournal(started, func(job protocol.Job) error {
		count++
		r.markAck("unknown", job.Seq, started)
		r.markAck(job.ID, job.Seq-1, started)
		r.markAck(job.ID, job.Seq, started.Add(-time.Second))
		if r.replay.progress.Acknowledged != count-1 {
			t.Fatal("unmatched acknowledgement counted as replay progress")
		}
		r.markAck(job.ID, job.Seq, started)
		r.markAck(job.ID, job.Seq, started)
		if err := r.publishPresence("Connecting"); err != nil {
			t.Fatal(err)
		}
		s := presenceinfo.Read(r.config.PresenceFile)
		if s.State != "Connecting" || s.Replay == nil || s.Replay.Acknowledged != count || s.Replay.Total != 3 {
			t.Fatal("each record may advance progress once")
		}
		return nil
	})
	if err != nil || count != 3 || r.replay != nil {
		t.Fatal("journal replay did not finish cleanly", err)
	}
	err = r.replayJournal(started, func(protocol.Job) error { return context.Canceled })
	if err != context.Canceled || r.replay != nil {
		t.Fatal("interrupted replay leaked progress into the next stream")
	}
}

func TestJournalPressureCompactsAndPersistsReplayIdentity(t *testing.T) {
	r := admissionRunner(t)
	seedAdmission(t, r, maxJobs)
	original := r.jobs["seed-0000"]
	got, err := r.accept(admissionJob("next"))
	if err != nil || got.State != "accepted" {
		t.Fatalf("admission: %+v %v", got, err)
	}
	receipt := r.jobs[original.ID]
	if !receipt.HistoryPruned || receipt.Digest != original.Digest || receipt.ResultDigest != protocol.RecordDigest(original) || receipt.Seq != original.Seq || !receipt.Updated.Equal(original.Updated) || len(receipt.Result.Stdout) != 0 {
		t.Fatal("compaction changed replay identity/outcome")
	}
	if len(r.journal.sizes) != maxJobs || len(r.journal.receipts) != 1 {
		t.Fatal("full-result bound changed")
	}
	j, jobs, err := openJournal(r.journal.dir, 720)
	if err != nil {
		t.Fatal(err)
	}
	r.journal, r.jobs = j, jobs
	for i := 0; i < 2; i++ {
		got, err = r.accept(original)
		if err != nil || !got.HistoryPruned || got.State != "succeeded" {
			t.Fatal("receipt replay lost", err)
		}
	}
	changed := original
	changed.Request.Executable = "different"
	changed.Digest = protocol.Digest(changed.Request)
	if _, err = r.accept(changed); err == nil {
		t.Fatal("changed duplicate admitted")
	}
	if err = r.journal.markAck(r.jobs, original.ID, original.Seq+1); err == nil {
		t.Fatal("future acknowledgment accepted")
	}
}

func TestJournalPressureProtectsEvidenceAndFailsClosed(t *testing.T) {
	for _, kind := range []string{"unacknowledged", "unknown", "active", "update", "write_failure", "old_broker"} {
		t.Run(kind, func(t *testing.T) {
			r := admissionRunner(t)
			old := admissionJob("retained")
			switch kind {
			case "unacknowledged":
				old.AckSeq = 0
			case "unknown":
				old.State = "outcome_unknown"
			case "active":
				old.State = "running"
			case "update":
				old.Request.Operation = "agent.update"
				old.Digest = protocol.Digest(old.Request)
			case "old_broker":
				r.journalReceipts = false
			}
			if err := r.journal.save(old); err != nil {
				t.Fatal(err)
			}
			r.jobs[old.ID] = old
			// Synthetic bookkeeping fills the count; only the real persisted
			// candidate may be reclaimed. No large fixture or cap override needed.
			for i := 1; i < maxJobs; i++ {
				r.journal.sizes[fmt.Sprint(i)] = 1
			}
			if kind == "write_failure" {
				r.journal.dir = filepath.Join(r.journal.dir, "missing")
			}
			got, err := r.accept(admissionJob("new"))
			if kind == "write_failure" {
				if err == nil {
					t.Fatal("persistence failure admitted work")
				}
				select {
				case <-r.fatal:
				default:
					t.Fatal("persistence failure not surfaced")
				}
			} else if err != nil || got.State != "failed" || !strings.Contains(got.Result.Error, "RESOURCE_LIMIT") {
				t.Fatalf("protected history admitted work: %+v %v", got, err)
			}
			if r.jobs[old.ID].HistoryPruned || r.jobs["new"].ID != "" {
				t.Fatal("refusal lost protected evidence or retained executable work")
			}
			r.snapshots()
		})
	}
}

func TestJournalBytePressureAndUnknownRetention(t *testing.T) {
	r := admissionRunner(t)
	// 63 active reservations plus a terminal result leave less than one
	// result reservation. Compacting the terminal bytes releases admission.
	for i := 0; i < 63; i++ {
		j := admissionJob(fmt.Sprint(i))
		j.State = "running"
		j.AckSeq = 0
		if err := r.journal.save(j); err != nil {
			t.Fatal(err)
		}
		r.jobs[j.ID] = j
	}
	old := admissionJob("terminal")
	if err := r.journal.save(old); err != nil {
		t.Fatal(err)
	}
	r.jobs[old.ID] = old
	if r.journal.canAccept(r.jobs) {
		t.Fatal("fixture has no byte pressure")
	}
	if err := r.journal.makeRoomLocked(r.jobs, time.Now(), true); err != nil || !r.journal.canAccept(r.jobs) {
		t.Fatal("byte pressure not reclaimed", err)
	}
	unknown := admissionJob("unknown")
	unknown.State = "outcome_unknown"
	unknown.Updated = time.Now().Add(-800 * time.Hour)
	if err := r.journal.save(unknown); err != nil {
		t.Fatal(err)
	}
	r.jobs[unknown.ID] = unknown
	r.prune()
	if r.jobs[unknown.ID].ID == "" {
		t.Fatal("unknown outcome aged away")
	}
}

func TestCompactedRealExecutionIsNeverRepeated(t *testing.T) {
	r := admissionRunner(t)
	seedAdmission(t, r, maxJobs-1)
	dir := t.TempDir()
	ledger := filepath.Join(dir, "invocations")
	release := filepath.Join(dir, "release")
	if err := os.WriteFile(release, []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	req := helperRequest("scheduled")
	req.Version = protocol.Version
	req.RequestID = "run-once"
	req.DeviceID = "d"
	req.Route = "native"
	req.Profile = "operator"
	req.Operation = "exec"
	req.TimeoutMS = 5000
	req.Env["TENDRIL_TEST_LEDGER"] = ledger
	req.Env["TENDRIL_TEST_RELEASE"] = release
	original := protocol.Job{ID: "run-once", Request: req, Digest: protocol.Digest(req), Expires: time.Now().Add(time.Minute)}
	if _, err := r.accept(original); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.work(ctx) }()
	deadline := time.Now().Add(8 * time.Second)
	var completed protocol.Job
	for time.Now().Before(deadline) {
		r.mu.Lock()
		completed = r.jobs[original.ID]
		r.mu.Unlock()
		if protocol.Terminal(completed.State) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if completed.State != "succeeded" {
		t.Fatal("actual child did not finish", completed.State)
	}
	r.markAck(completed.ID, completed.Seq, time.Now())
	// Force this completed record to be the oldest eligible candidate.
	r.mu.Lock()
	old := r.jobs[completed.ID]
	old.Updated = time.Now().Add(-2 * time.Hour)
	r.jobs[old.ID] = old
	if err := r.journal.save(old); err != nil {
		t.Fatal(err)
	}
	r.mu.Unlock()
	if _, err := r.accept(admissionJob("capacity-trigger")); err != nil {
		t.Fatal(err)
	}
	j, jobs, err := openJournal(r.journal.dir, 720)
	if err != nil {
		t.Fatal(err)
	}
	r.journal, r.jobs = j, jobs
	got, err := r.accept(original)
	if err != nil || !got.HistoryPruned || got.State != "succeeded" {
		t.Fatal("restart lost invocation receipt", err)
	}
	// A real scheduler pass after replay must have no runnable copy.
	ctx, cancel = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { defer close(done); r.work(ctx) }()
	cancel()
	<-done
	b, err := os.ReadFile(ledger)
	if err != nil || string(b) != "once\n" {
		t.Fatalf("invocation ledger: %q %v", b, err)
	}
}

// Full protected history must refuse work without trapping the runner mutex.
// The deadline also makes the original nested-lock regression fail promptly.
func TestFullJournalAdmissionRemainsResponsive(t *testing.T) {
	j, jobs, err := openJournal(t.TempDir(), 720)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxJobs; i++ {
		j.sizes[fmt.Sprint(i)] = 1
	}
	r := &runner{journal: j, jobs: jobs, changed: make(chan struct{}, 1)}
	req := protocol.Request{Version: protocol.Version, RequestID: "new", DeviceID: "d", Route: "native", Profile: "operator", Operation: "exec", Executable: "unused", TimeoutMS: 1000}
	r.config = protocol.Config{DeviceID: "d", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	done := make(chan error, 1)
	go func() {
		got, err := r.accept(protocol.Job{ID: "new", Request: req, Digest: protocol.Digest(req), Expires: time.Now().Add(time.Minute)})
		if err == nil && (got == nil || !strings.Contains(got.Result.Error, "RESOURCE_LIMIT")) {
			err = fmt.Errorf("expected bounded capacity refusal: %+v", got)
		}
		if err == nil {
			r.snapshots()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("journal admission deadlocked; snapshots/presence cannot acquire runner lock")
	}
}
