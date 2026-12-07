package endpoint

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type fakePty struct {
	mu       sync.Mutex
	writes   int
	kills    int
	cleans   int
	blockW   chan struct{} // when open-ish, WriteInput blocks until closed
	outBlock chan struct{}
}

func (f *fakePty) Start(string) error { return nil }
func (f *fakePty) WriteInput(p []byte) error {
	f.mu.Lock()
	f.writes++
	f.mu.Unlock()
	if f.blockW != nil {
		<-f.blockW
	}
	return nil
}
func (f *fakePty) ReadOutput(p []byte) (int, error) {
	<-f.outBlock // never returns during the test
	return 0, errors.New("closed")
}
func (f *fakePty) Resize(int32, int32) error { return nil }
func (f *fakePty) Kill() {
	f.mu.Lock()
	f.kills++
	f.mu.Unlock()
	if f.blockW != nil {
		close(f.blockW) // a stalled write unblocks once the process dies
		f.blockW = nil
	}
}
func (f *fakePty) WaitExit() int32 { return -1 }
func (f *fakePty) Cleanup() {
	f.mu.Lock()
	f.cleans++
	f.mu.Unlock()
}

// A shell that stops consuming input must not stall the device stream:
// queued keystrokes shed with an explicit error frame, teardown still
// kills the process and cleans the backend exactly once.
func TestInputOverflowShedsAndTeardownIsIdempotent(t *testing.T) {
	f := &fakePty{blockW: make(chan struct{}), outBlock: make(chan struct{})}
	r := &runner{config: protocol.Config{Capabilities: []string{"terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 128)}
	s := &ptySession{backend: f, in: make(chan []byte, 4), wdone: make(chan struct{})}
	r.sessions["x"] = s
	go r.inputSession(s)
	for i := 0; i < 8; i++ { // 1 in-flight + 4 queued fit; 3 must shed
		r.handleSession(protocol.SessionFrame{ID: "x", Op: "input"}, []byte("k"))
	}
	sheds := 0
	deadline := time.After(2 * time.Second)
	for sheds < 3 {
		select {
		case m := <-r.sessionOut:
			if m.Session.Op == "error" && m.Session.Error != "" && len(m.Session.Error) > 0 {
				sheds++
			}
		case <-deadline:
			t.Fatalf("expected 3 shed frames, got %d", sheds)
		}
	}
	// The queue is full and a WriteInput is stalled: close must still
	// terminate promptly (kill unblocks the write; grace then cleanup).
	start := time.Now()
	r.closeSession("x", 0)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("closeSession took %v with a stalled writer", d)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kills != 1 {
		t.Fatalf("kills=%d want 1", f.kills)
	}
	if f.cleans != 1 {
		t.Fatalf("cleans=%d want 1 (teardown from multiple paths must clean once)", f.cleans)
	}
	// Regression for the shared sync.Once bug: kill-then-close (the
	// backpressure path followed by an explicit close) still cleans up.
	s2 := &fakePty{outBlock: make(chan struct{})}
	sx := &ptySession{backend: s2, in: make(chan []byte, 1), wdone: make(chan struct{})}
	go r.inputSession(sx)
	sx.killOnce.Do(s2.Kill)
	sx.stop()
	sx.stop()
	s2.mu.Lock()
	defer s2.mu.Unlock()
	if s2.cleans != 1 || s2.kills != 1 {
		t.Fatalf("kills=%d cleans=%d want 1 and 1", s2.kills, s2.cleans)
	}
}
