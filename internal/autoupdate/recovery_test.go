package autoupdate

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/thortain/tendril-public/internal/protocol"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The product deliberately rejects path aliases. Some Windows runners put
// the temporary directory behind a short-name alias, so test fixtures must
// resolve that existing parent before exercising the checks.
func canonicalTestTempDir(t *testing.T) string {
	t.Helper()
	temp := t.TempDir()
	dir, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatalf("resolve temporary fixture directory %q: %v", temp, err)
	}
	return dir
}

func TestRecoveryNeverDiscardsUnfinishedEvidence(t *testing.T) {
	c := Config{endpoint: protocol.Config{StateDir: canonicalTestTempDir(t)}}
	dir := filepath.Join(c.endpoint.StateDir, "journal")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	req := protocol.Request{Version: protocol.Version, RequestID: "original", DeviceID: "fixture", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	good := protocol.Job{ID: strings.Repeat("a", 32), Request: req, Digest: protocol.Digest(req), Seq: 3, AckSeq: 3, State: "succeeded"}
	path := filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(good.ID))))
	for _, tc := range []struct {
		name   string
		change func(*protocol.Job)
		ok     bool
	}{
		{"acknowledged terminal", func(j *protocol.Job) {}, true},
		{"running", func(j *protocol.Job) { j.State = "running" }, false},
		{"unknown", func(j *protocol.Job) { j.State = "outcome_unknown" }, false},
		{"not acknowledged", func(j *protocol.Job) { j.AckSeq-- }, false},
		{"digest changed", func(j *protocol.Job) { j.Request.Executable = "different" }, false},
		{"supervisor forged", func(j *protocol.Job) { j.Supervisor = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := good
			tc.change(&j)
			before, _ := json.Marshal(j)
			if err := os.WriteFile(path, before, 0600); err != nil {
				t.Fatal(err)
			}
			if err := c.recoveryJournalSafe(); (err == nil) != tc.ok {
				t.Fatalf("unexpected admission %v", err)
			}
			after, _ := os.ReadFile(path)
			if string(after) != string(before) {
				t.Fatal("retained evidence changed")
			}
		})
	}
	if err := os.WriteFile(path, []byte("{partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if c.recoveryJournalSafe() == nil {
		t.Fatal("corrupt evidence admitted")
	}
	b, _ := json.Marshal(good)
	_ = os.WriteFile(path, b, 0600)
	transferDir := filepath.Join(c.endpoint.StateDir, "transfers")
	_ = os.Mkdir(transferDir, 0700)
	transferPath := filepath.Join(transferDir, "transfer.json")
	_ = os.WriteFile(transferPath, []byte(`{"transfer":{"state":"receiving"}}`), 0600)
	if c.recoveryJournalSafe() == nil {
		t.Fatal("unfinished transfer admitted")
	}
	_ = os.WriteFile(transferPath, []byte(`{"transfer":{"state":"succeeded"}}`), 0600)
	if err := c.recoveryJournalSafe(); err != nil {
		t.Fatal(err)
	}
}

func TestRecoveryScansBeyondPreviousJournalLimit(t *testing.T) {
	c := Config{endpoint: protocol.Config{StateDir: canonicalTestTempDir(t)}}
	dir := filepath.Join(c.endpoint.StateDir, "journal")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	req := protocol.Request{Version: protocol.Version, RequestID: "fixture", DeviceID: "fixture", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	for i := 0; i < 10001; i++ {
		j := protocol.Job{ID: fmt.Sprintf("fixture-%05d", i), Request: req, Digest: protocol.Digest(req), Seq: 3, AckSeq: 3, State: "succeeded"}
		b, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("%x.json", sha256.Sum256([]byte(j.ID)))
		if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.recoveryJournalSafe(); err != nil {
		t.Fatal(err)
	}
}
