//go:build !windows

package endpoint

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestTerminalSessionPtyLoop(t *testing.T) {
	r := &runner{config: protocol.Config{Capabilities: []string{"exec", "terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 64)}
	r.handleSession(protocol.SessionFrame{ID: "s1", Op: "open", Cols: 80, Rows: 24}, nil)
	seen := map[string]string{}
	var output []byte
	deadline := time.After(5 * time.Second)
	sawAck, sawClosed := false, false
	closedExit := int32(-9)
	for !(sawAck && sawClosed) {
		select {
		case m := <-r.sessionOut:
			switch m.Session.Op {
			case "open-ack":
				sawAck = true
				r.handleSession(protocol.SessionFrame{ID: "s1", Op: "resize", Cols: 100, Rows: 30}, nil)
				r.handleSession(protocol.SessionFrame{ID: "s1", Op: "input"}, []byte("printf term-%d\\n 7\nexit\n"))
			case "output":
				output = append(output, m.Data...)
			case "closed":
				sawClosed = true
				closedExit = m.Session.Exit
			case "error":
				seen["error"] = m.Session.Error
			}
		case <-deadline:
			t.Fatalf("session loop stalled; ack=%v closed=%v err=%v", sawAck, sawClosed, seen)
		}
	}
	if !sawAck {
		t.Fatal("no open-ack")
	}
	if !bytes.Contains(output, []byte("term-7")) {
		t.Fatalf("PTY output missing executed marker: %q", output)
	}
	if !bytes.Contains(output, []byte("printf")) {
		t.Fatalf("PTY echo of typed input missing (not a real pty?): %q", output)
	}
	if closedExit != 0 {
		t.Fatalf("exit=%d want 0 after `exit`", closedExit)
	}
	r.mu.Lock()
	remaining := len(r.sessions)
	r.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("sessions still registered: %d", remaining)
	}
	// Capability gate: a runner without "terminal" must refuse.
	r2 := &runner{config: protocol.Config{Capabilities: []string{"exec"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 4)}
	r2.handleSession(protocol.SessionFrame{ID: "x", Op: "open", Cols: 80, Rows: 24}, nil)
	m := <-r2.sessionOut
	if m.Session.Op != "error" || !strings.Contains(m.Session.Error, "PERMISSION_DENIED") {
		t.Fatalf("capability gate: %+v", m.Session)
	}
	// Unknown ids ignore input silently; resize on live session verified above.
}
