package endpoint

import (
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateSignalRequiresTerminalAckInSameSession(t *testing.T) {
	dir := t.TempDir()
	journal, jobs, err := openJournal(filepath.Join(dir, "journal"), 0)
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{config: protocol.Config{StateDir: dir}, journal: journal, jobs: jobs}
	now := time.Now().UTC()
	j := protocol.Job{ID: "test-job", Request: protocol.Request{Operation: "agent.update"}, State: "succeeded", Seq: 2, StartedAt: now, FinishedAt: now, Expires: now.Add(time.Minute)}
	if err = journal.save(j); err != nil {
		t.Fatal(err)
	}
	jobs[j.ID] = j
	r.markAck(j.ID, 1, now.Add(-time.Second))
	if _, err = os.Stat(updatecontrol.SignalPath(dir)); !os.IsNotExist(err) {
		t.Fatal("signal before terminal ack")
	}
	r.markAck(j.ID, 2, now.Add(time.Second))
	if _, err = os.Stat(updatecontrol.SignalPath(dir)); !os.IsNotExist(err) {
		t.Fatal("signal replayed after reconnect")
	}
	r.markAck(j.ID, 2, now.Add(-time.Second))
	if _, err = os.Stat(updatecontrol.SignalPath(dir)); err != nil {
		t.Fatal("same-session terminal acknowledgement did not signal", err)
	}
}
