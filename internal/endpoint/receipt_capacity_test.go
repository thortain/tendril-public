package endpoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestReceiptsPastOldLimitPreserveReplayAcrossRestart(t *testing.T) {
	r := admissionRunner(t)
	original := admissionJob("large-write")
	original.Request.Operation = "files.write"
	original.Request.Content = []byte(strings.Repeat("realistic repeated test payload ", 8000))
	original.Digest = protocol.Digest(original.Request)
	if err := r.journal.save(original); err != nil {
		t.Fatal(err)
	}
	r.jobs[original.ID] = original
	for i := 1; i < maxJobs; i++ {
		r.journal.sizes[strings.Repeat("x", i)] = 1
	}
	// The old 32 MiB allowance was full on real systems; it no longer prevents
	// retaining another receipt or admitting an unrelated job.
	r.journal.receiptTotal = 32 << 20
	if err := r.journal.makeRoomLocked(r.jobs, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(r.journal.dir, recordName(original.ID))
	_, jobs, err := openJournal(r.journal.dir, 720)
	if err != nil {
		t.Fatal(err)
	}
	got := jobs[original.ID]
	if !got.HistoryPruned || got.Digest != original.Digest || protocol.Digest(got.Request) != original.Digest || got.AckSeq != original.AckSeq {
		t.Fatal("receipt identity changed during storage or reload")
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openJournal(r.journal.dir, 720); err == nil {
		t.Fatal("corrupt receipt was accepted")
	}
}
