package endpoint

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpdateDrainRefusesUnfinishedOrUnconfirmedWork(t *testing.T) {
	state := t.TempDir()
	r := &runner{config: protocol.Config{StateDir: state}, jobs: map[string]protocol.Job{}, sessions: map[string]*ptySession{}}
	req := updatecontrol.Request{Nonce: strings.Repeat("a", 32), Expires: time.Now().Add(time.Minute)}
	b, _ := json.Marshal(req)
	if e := os.WriteFile(updatecontrol.RequestPath(state), b, 0600); e != nil {
		t.Fatal(e)
	}
	if !r.updateReady() {
		t.Fatal("idle endpoint did not accept drain")
	}
	r.running = map[string]context.CancelFunc{"read": func() {}}
	if r.updateReady() {
		t.Fatal("active read lane allowed replacement")
	}
	delete(r.running, "read")
	r.jobs["a"] = protocol.Job{State: "running", Seq: 2, AckSeq: 2}
	if r.updateReady() {
		t.Fatal("running job allowed replacement")
	}
	r.jobs["a"] = protocol.Job{State: "succeeded", Seq: 3, AckSeq: 2}
	if r.updateReady() {
		t.Fatal("unconfirmed result allowed replacement")
	}
	r.jobs["a"] = protocol.Job{State: "outcome_unknown", Seq: 3, AckSeq: 3}
	if r.updateReady() {
		t.Fatal("unknown outcome allowed replacement")
	}
	r.jobs["a"] = protocol.Job{State: "succeeded", Seq: 3, AckSeq: 3}
	r.sessions["t"] = &ptySession{}
	if r.updateReady() {
		t.Fatal("open terminal allowed replacement")
	}
	delete(r.sessions, "t")
	if e := os.MkdirAll(r.transferDir(), 0700); e != nil {
		t.Fatal(e)
	}
	completed, _ := json.Marshal(transferMeta{Transfer: protocol.Transfer{State: "succeeded"}})
	for i := 0; i < 300; i++ {
		if e := os.WriteFile(filepath.Join(r.transferDir(), fmt.Sprintf("done-%04d.json", i)), completed, 0600); e != nil {
			t.Fatal(e)
		}
	}
	tm := transferMeta{Transfer: protocol.Transfer{State: "running", Expires: time.Now().Add(time.Hour)}}
	b, _ = json.Marshal(tm)
	p := filepath.Join(r.transferDir(), "pending.json")
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
	if r.updateReady() {
		t.Fatal("unfinished transfer allowed replacement")
	}
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if !r.updateReady() {
		t.Fatal("acknowledged terminal history should permit update")
	}
	req.Expires = time.Now().Add(-time.Second)
	b, _ = json.Marshal(req)
	_ = os.WriteFile(updatecontrol.RequestPath(state), b, 0600)
	if r.updateReady() {
		t.Fatal("stale request permitted drain")
	}
}
