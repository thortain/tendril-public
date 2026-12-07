//go:build windows

package endpoint

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"github.com/thortain/tendril-public/internal/protocol"
	"golang.org/x/sys/windows"
)

// Closing a real pseudo console must terminate its observed child process.
// Hold that child's handle so unrelated processes and PID reuse cannot affect
// the assertion; cleanup remains scoped even when the regression reappears.
func TestConPtyCloseTakesProcessTree(t *testing.T) {
	r := &runner{config: protocol.Config{Capabilities: []string{"exec", "terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 64)}
	shell := `powershell.exe -NoLogo -NoProfile -Command "$p=Start-Process ping.exe -ArgumentList '-n 120 127.0.0.1' -NoNewWindow -PassThru; Write-Output ('TREE_CHILD=' + $p.Id + ';'); Wait-Process -Id $p.Id"`
	r.handleSession(protocol.SessionFrame{ID: "t", Op: "open", Shell: shell, Cols: 120, Rows: 24}, nil)
	t.Cleanup(r.closeAllSessions)
	var child windows.Handle
	var output []byte
	marker := regexp.MustCompile(`TREE_CHILD=([0-9]+);`)
	deadline := time.NewTimer(30 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case m := <-r.sessionOut:
			switch m.Session.Op {
			case "output":
				output = append(output, m.Data...)
				if match := marker.FindSubmatch(output); child == 0 && match != nil {
					pid, _ := strconv.ParseUint(string(match[1]), 10, 32)
					var err error
					child, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
					if err != nil {
						t.Fatal(err)
					}
					defer windows.CloseHandle(child)
					defer windows.TerminateProcess(child, 1)
					if state, err := windows.WaitForSingleObject(child, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
						t.Fatalf("child was not running before close: state=%d err=%v", state, err)
					}
					r.handleSession(protocol.SessionFrame{ID: "t", Op: "close"}, nil)
					deadline.Reset(10 * time.Second)
				}
			case "closed":
				if child == 0 {
					t.Fatal("session closed before child was observed")
				}
				if state, err := windows.WaitForSingleObject(child, 5000); err != nil || state != windows.WAIT_OBJECT_0 {
					t.Fatalf("observed child survived session close: state=%d err=%v", state, err)
				}
				return
			case "error":
				t.Fatalf("conpty error frame: %s", m.Session.Error)
			}
		case <-deadline.C:
			if child == 0 {
				t.Fatalf("test shell never reported a child; close was not requested; output=%q", output)
			}
			t.Fatalf("session tree close did not complete after observed child; output=%q", output)
		}
	}
}

func TestTerminalSessionConPtyLoop(t *testing.T) {
	r := &runner{config: protocol.Config{Capabilities: []string{"exec", "terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 64)}
	// No-input shape: the marker executes via -Command, proving spawn on
	// a real pseudo console, output streaming and exit plumbing. The
	// interactive input leg stays exercised on Unix PTYs until the
	// ConPTY input path has had live-host attention.
	r.handleSession(protocol.SessionFrame{ID: "c", Op: "open", Shell: "cmd.exe", Cols: 100, Rows: 30}, nil)
	var output []byte
	sawAck, sawClosed, typed := false, false, false
	closedExit := int32(-9)
	deadline := time.After(60 * time.Second)
	check := time.NewTicker(10 * time.Second)
	defer check.Stop()
	for !(sawAck && sawClosed) {
		select {
		case m := <-r.sessionOut:
			switch m.Session.Op {
			case "open-ack":
				sawAck = true
			case "output":
				output = append(output, m.Data...)
				// Type only once the shell has drawn a prompt. Writing
				// keystrokes into the ConPTY input pipe before the child
				// has any console input reader was previously a black
				// hole on these runners; this ordering mirrors what a
				// real operator's terminal does.
				if !typed && bytes.Contains(output, []byte(">")) {
					typed = true
					r.handleSession(protocol.SessionFrame{ID: "c", Op: "input"}, []byte("echo conpty-marker\rexit\r"))
				}
			case "closed":
				sawClosed = true
				closedExit = m.Session.Exit
			case "error":
				t.Fatalf("conpty error frame: %s", m.Session.Error)
			}
		case <-check.C:
			t.Logf("progress: ack=%v closed=%v bytes=%d", sawAck, sawClosed, len(output))
		case <-deadline:
			b := r.sessions["c"]
			desc := "session gone"
			if b != nil {
				desc = fmt.Sprintf("backend=%T proc=%v hpc=%v", b.backend, b.backend.(*conPty).proc, b.backend.(*conPty).hpc)
			}
			t.Fatalf("conpty loop stalled; ack=%v closed=%v output=%q state=%s", sawAck, sawClosed, output, desc)
		}
	}
	if !bytes.Contains(output, []byte("conpty-marker")) {
		t.Fatalf("conpty output missing executed marker: %q", output)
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
}

func TestConPTYExplicitCloseAndHandleCleanup(t *testing.T) {
	// An unused backend exercises cleanup after admission/start failure too.
	b, err := newPtyBackend(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	c := b.(*conPty)
	handles := []windows.Handle{c.inRead, c.outWrite, c.inWrite, c.outRead}
	b.Cleanup()
	getInfo := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetHandleInformation")
	for _, handle := range handles {
		var flags uint32
		valid, _, _ := getInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&flags)))
		if valid != 0 {
			t.Fatal("pipe handle survived ConPTY cleanup")
		}
	}
	r := &runner{config: protocol.Config{Route: "native", Capabilities: []string{"terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 64)}
	r.handleSession(protocol.SessionFrame{ID: "explicit", Op: "open", Cols: 80, Rows: 24, Shell: "cmd.exe"}, nil)
	t.Cleanup(r.closeAllSessions)
	deadline := time.After(5 * time.Second)
	var output []byte
prompt:
	for {
		select {
		case m := <-r.sessionOut:
			if m.Session.Op == "error" {
				t.Fatal(m.Session.Error)
			}
			output = append(output, m.Data...)
			if bytes.Contains(output, []byte(">")) {
				break prompt
			}
		case <-deadline:
			t.Fatal("native shell did not draw a prompt")
		}
	}
	s := r.sessions["explicit"]
	done := make(chan struct{})
	go func() { r.closeSession("explicit", 0); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("explicit close blocked while output reader was active")
	}
	select {
	case <-s.backend.(*conPty).readerDone:
	default:
		t.Fatal("output reader leaked after close")
	}
	select {
	case <-s.backend.(*conPty).done:
	default:
		t.Fatal("shell survived close")
	}
}

// Regression for the CI hang: closing a session while a synchronous
// ReadFile is still pending on the ConPTY output pipe used to wedge
// CloseHandle(outRead) forever inside Cleanup - the pending read only
// ends once every write end of the pipe is closed, and nothing did that
// before the pseudo console teardown was reordered. The deadlock showed
// up as a 10-minute test timeout, so the close is deliberately raced
// against fresh pending reads: the completion frame must arrive after
// teardown, rather than merely accepting the asynchronous close request.
func TestConPtyCloseWithPendingOutputRead(t *testing.T) {
	for i := 0; i < 12; i++ {
		r := &runner{config: protocol.Config{Capabilities: []string{"exec", "terminal"}}, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 64)}
		t.Cleanup(r.closeAllSessions)
		r.handleSession(protocol.SessionFrame{ID: "t", Op: "open", Shell: "cmd.exe", Cols: 80, Rows: 24}, nil)
		select {
		case m := <-r.sessionOut:
			if m.Session.Op != "open-ack" {
				t.Fatalf("iteration %d: expected open acknowledgement, got %+v", i, m.Session)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("iteration %d: no session frame from fresh cmd.exe session", i)
		}
		// The close request returns asynchronously. Only the terminal frame
		// proves the pending reader and process teardown actually completed.
		r.handleSession(protocol.SessionFrame{ID: "t", Op: "close"}, nil)
		deadline := time.NewTimer(10 * time.Second)
	waitClosed:
		for {
			select {
			case m := <-r.sessionOut:
				if m.Session.Op == "closed" {
					break waitClosed
				}
				if m.Session.Op == "error" {
					t.Fatalf("iteration %d: %s", i, m.Session.Error)
				}
			case <-deadline.C:
				t.Fatalf("iteration %d: no observed close with a pending ConPTY output read", i)
			}
		}
		deadline.Stop()
	}
}
