package endpoint

import (
	"io"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Pause natural-exit teardown after it closes input, before removing the
// session. An in-flight input frame used to panic in this precise interval.
type exitingPTY struct{ killed, release chan struct{} }

func (*exitingPTY) Start(string) error             { return nil }
func (*exitingPTY) WriteInput([]byte) error        { return nil }
func (*exitingPTY) ReadOutput([]byte) (int, error) { return 0, io.EOF }
func (*exitingPTY) Resize(int32, int32) error      { return nil }
func (p *exitingPTY) Kill()                        { close(p.killed); <-p.release }
func (*exitingPTY) WaitExit() int32                { return 7 }
func (*exitingPTY) Cleanup()                       {}

func TestInputDuringNaturalSessionExit(t *testing.T) {
	p := &exitingPTY{killed: make(chan struct{}), release: make(chan struct{})}
	s := &ptySession{backend: p, in: make(chan []byte, 64), wdone: make(chan struct{})}
	close(s.wdone)
	r := &runner{sessions: map[string]*ptySession{"exit": s}, sessionOut: make(chan protocol.Message, 4)}
	done := make(chan struct{})
	go func() { r.pumpSession("exit", s); close(done) }()
	select {
	case <-p.killed:
	case <-time.After(time.Second):
		t.Fatal("teardown not reached")
	}
	var panicValue any
	func() {
		defer func() { panicValue = recover() }()
		r.handleSession(protocol.SessionFrame{ID: "exit", Op: "input"}, []byte("late input"))
	}()
	close(p.release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("teardown did not complete")
	}
	if panicValue != nil {
		t.Fatalf("late input panicked: %v", panicValue)
	}
	m := <-r.sessionOut
	if m.Session.Op != "closed" || m.Session.Exit != 7 {
		t.Fatalf("lost native exit: %+v", m.Session)
	}
}

// A congested endpoint stream must delay the final observation, not lose it.
// Exercise the former two-second control-frame drop boundary explicitly.
func TestSessionCompletionSurvivesBlockedStream(t *testing.T) {
	s := &ptySession{}
	r := &runner{sessions: map[string]*ptySession{"pending": s}, sessionOut: make(chan protocol.Message, 1)}
	r.sessionOut <- protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: "pending", Op: "output"}, Data: []byte("earlier")}
	done := make(chan struct{})
	go func() { r.finishSession("pending", s, 7); close(done) }()
	t.Cleanup(func() { s.discardOutput.Store(true); <-done })
	select {
	case <-done:
		t.Fatal("completion was discarded while the stream was full")
	case <-time.After(2200 * time.Millisecond):
	}
	r.mu.Lock()
	retained := r.sessions["pending"] == s
	r.mu.Unlock()
	if !retained {
		t.Fatal("session ownership disappeared before its final observation was queued")
	}
	if m := <-r.sessionOut; string(m.Data) != "earlier" {
		t.Fatal("earlier output was overwritten by completion")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("completion did not resume when the stream drained")
	}
	m := <-r.sessionOut
	if m.Session.Op != "closed" || m.Session.Exit != 7 {
		t.Fatalf("native completion lost: %+v", m.Session)
	}
}

func TestSessionCompletionDiscardedOnStreamLoss(t *testing.T) {
	s := &ptySession{}
	r := &runner{sessions: map[string]*ptySession{"old": s}, sessionOut: make(chan protocol.Message)}
	done := make(chan struct{})
	go func() { r.finishSession("old", s, 7); close(done) }()
	s.discardOutput.Store(true)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("lost stream left a completion worker blocked")
	}
	if len(r.sessions) != 0 {
		t.Fatal("lost stream retained its session")
	}
	select {
	case <-r.sessionOut:
		t.Fatal("old completion leaked into a replacement stream")
	default:
	}
}
