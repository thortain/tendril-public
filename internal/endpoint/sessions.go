package endpoint

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Interactive terminal sessions ride the device stream outside the durable
// journal by design: keystrokes are not audit records and a reconnect ends
// sessions rather than replaying them. The device must grant the explicit
// "terminal" capability; execution identity and profile gates stay identical
// to every other operation. A platform backend abstracts Unix PTYs and
// Windows ConPTY behind one interface.

type ptyBackend interface {
	Start(shell string) error
	WriteInput(p []byte) error
	ReadOutput(p []byte) (int, error)
	Resize(cols, rows int32) error
	Kill()
	WaitExit() int32
	Cleanup()
}

type ptySession struct {
	backend       ptyBackend
	in            chan []byte
	wdone         chan struct{}
	pumpDone      chan struct{}
	closeOnce     sync.Once
	finishOnce    sync.Once
	discardOutput atomic.Bool
	inputMu       sync.Mutex
	stopped       bool
	// Distinct one-shots: killing the process, closing the input queue
	// and releasing backend resources must each run at most once but in
	// whatever order the paths reach them (a backpressure kill must not
	// swallow the later cleanup, which shared one Once used to do).
	killOnce, cleanupOnce sync.Once
	dropped               int64
}

// stop tears the session down safely: input queue closed (writer drains
// or observes the dead backend), process killed, writer given a grace
// window, then handles released — safe from any path, any number of
// times.
func (s *ptySession) stop() {
	s.inputMu.Lock()
	if !s.stopped {
		s.stopped = true
		close(s.in)
	}
	s.inputMu.Unlock()
	s.killOnce.Do(s.backend.Kill)
	s.backend.WaitExit() // closed must describe an observed process exit
	select {
	case <-s.wdone:
	case <-time.After(2 * time.Second):
	}
	s.cleanupOnce.Do(s.backend.Cleanup)
}

func (r *runner) handleSession(f protocol.SessionFrame, data []byte) {
	switch f.Op {
	case "open":
		r.sessionOpen(f)
	case "input":
		r.withSession(f.ID, func(s *ptySession) {
			s.inputMu.Lock()
			if s.stopped {
				s.inputMu.Unlock()
				return
			}
			// Keystrokes go to a per-session writer goroutine: a shell
			// that stops consuming its input pipe must never stall the
			// device stream loop. Overflow sheds keystrokes explicitly
			// rather than silently or by blocking.
			select {
			case s.in <- data:
				s.inputMu.Unlock()
			default:
				s.dropped++
				dropped := s.dropped
				s.inputMu.Unlock()
				r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: fmt.Sprintf("SESSION_INPUT_DROPPED: input queue full (%d dropped)", dropped)})
			}
		})
	case "resize":
		r.withSession(f.ID, func(s *ptySession) {
			s.inputMu.Lock()
			defer s.inputMu.Unlock()
			if s.stopped {
				return
			}
			if f.Cols <= 0 || f.Cols > 1000 || f.Rows <= 0 || f.Rows > 1000 {
				r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "SESSION_RESIZE_FAILED: terminal size out of range"})
				return
			}
			if e := s.backend.Resize(f.Cols, f.Rows); e != nil {
				r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "SESSION_RESIZE_FAILED: " + e.Error()})
			}
		})
	case "close":
		r.withSession(f.ID, func(s *ptySession) { s.closeOnce.Do(func() { go r.closeSession(f.ID, 0) }) })
	}
}

func (r *runner) sessionOpen(f protocol.SessionFrame) {
	if !protocol.CapabilityAllowed(r.config.Capabilities, "terminal") {
		r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "PERMISSION_DENIED: terminal capability not granted"})
		return
	}
	if f.Cols <= 0 || f.Cols > 1000 || f.Rows <= 0 || f.Rows > 1000 {
		r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "INVALID_SESSION: terminal size out of range"})
		return
	}
	backend, e := newPtyBackend(f.Cols, f.Rows)
	if e != nil {
		r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "SESSION_UNSUPPORTED: " + e.Error()})
		return
	}
	shell := f.Shell
	if shell == "" {
		shell = defaultShell()
	}
	s := &ptySession{backend: backend, in: make(chan []byte, 64), wdone: make(chan struct{}), pumpDone: make(chan struct{})}
	r.mu.Lock()
	if len(r.sessions) >= 16 {
		r.mu.Unlock()
		backend.Cleanup()
		r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "RESOURCE_LIMIT: terminal session limit"})
		return
	}
	r.sessions[f.ID] = s
	r.mu.Unlock()
	if e = backend.Start(shell); e != nil {
		r.deleteSession(f.ID)
		backend.Cleanup()
		r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "error", Error: "SESSION_START_FAILED: " + e.Error()})
		return
	}
	go r.inputSession(s)
	r.emitSession(protocol.SessionFrame{ID: f.ID, Op: "open-ack"})
	go r.pumpSession(f.ID, s)
}

// inputSession is the sole writer to the backend input pipe, kept off the
// device stream loop so a stalled shell cannot wedge the connection.
func (r *runner) inputSession(s *ptySession) {
	defer close(s.wdone)
	for b := range s.in {
		if e := s.backend.WriteInput(b); e != nil {
			return // teardown paths surface the real error via output/exit
		}
	}
}

func (r *runner) pumpSession(id string, s *ptySession) {
	if s.pumpDone != nil {
		defer close(s.pumpDone)
	}
	buf := make([]byte, 8192)
	for {
		n, e := s.backend.ReadOutput(buf)
		if n > 0 && !s.discardOutput.Load() {
			out := make([]byte, n)
			copy(out, buf[:n])
			if !r.emitSessionFrame(protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: id, Op: "output"}, Data: out}, true) {
				// A stuck consumer must not wedge the endpoint: end the
				// session rather than buffer output forever.
				s.killOnce.Do(s.backend.Kill)
			}
		}
		if e != nil {
			code := s.backend.WaitExit()
			s.stop()
			r.finishSession(id, s, code)
			return
		}
	}
}

func (r *runner) withSession(id string, fn func(*ptySession)) {
	r.mu.Lock()
	s := r.sessions[id]
	r.mu.Unlock()
	if s != nil {
		fn(s)
	}
}

func (r *runner) closeSession(id string, exit int32) {
	r.mu.Lock()
	s := r.sessions[id]
	r.mu.Unlock()
	if s == nil {
		return
	}
	s.stop()
	// Let the reader publish preceding bytes and its final observation before
	// returning. Close runs off the device stream so that it can keep draining.
	if s.pumpDone != nil {
		<-s.pumpDone
	}
	r.finishSession(id, s, exit)
}

func (r *runner) finishSession(id string, s *ptySession, exit int32) {
	s.finishOnce.Do(func() {
		r.mu.Lock()
		owned := r.sessions[id] == s
		r.mu.Unlock()
		if !owned {
			return
		}
		// Completion cannot use the best-effort advisory/output path: dropping
		// it after two seconds would strand the broker's closing record. Keep
		// the bounded session slot until queued or the owning stream ends.
		retry := time.NewTicker(100 * time.Millisecond)
		defer retry.Stop()
		final := protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: id, Op: "closed", Exit: exit}}
		for !s.discardOutput.Load() {
			r.mu.Lock()
			select {
			case r.sessionOut <- final:
				delete(r.sessions, id)
				r.mu.Unlock()
				return
			default:
				r.mu.Unlock()
			}
			<-retry.C
		}
		r.mu.Lock()
		if r.sessions[id] == s {
			delete(r.sessions, id)
		}
		r.mu.Unlock()
	})
}

func (r *runner) deleteSession(id string) {
	r.mu.Lock()
	delete(r.sessions, id)
	r.mu.Unlock()
}

func (r *runner) emitSession(f protocol.SessionFrame) {
	r.emitSessionFrame(protocol.Message{Kind: "session", Session: &f}, false)
}

// emitSessionFrame queues one session message for the stream loop, the only
// sender on the connection. Output frames may wait briefly for the loop to
// drain; control frames assume the buffered channel is available.
func (r *runner) emitSessionFrame(m protocol.Message, blocking bool) bool {
	select {
	case r.sessionOut <- m:
		return true
	default:
	}
	if !blocking {
		select {
		case r.sessionOut <- m:
			return true
		case <-time.After(2 * time.Second):
			log.Printf("session control frame dropped: %s %s", m.Session.ID, m.Session.Op)
			return false
		}
	}
	select {
	case r.sessionOut <- m:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

func (r *runner) closeAllSessions() {
	r.mu.Lock()
	ids := make([]string, 0, len(r.sessions))
	for id, session := range r.sessions {
		session.discardOutput.Store(true) // the old stream cannot receive any more output
		ids = append(ids, id)
	}
	r.mu.Unlock()
	for _, id := range ids {
		r.closeSession(id, -1)
	}
}
