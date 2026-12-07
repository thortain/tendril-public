package broker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Broker-side relay for interactive terminal sessions. Sessions are
// deliberately not durable: they exist only while the client polls and the
// device stream lives. A reconnect of either side closes them. Output is
// buffered per session; a client that stops polling drains the buffer into
// oblivion and then observes the close, matching how a real terminal on a
// dead link behaves.

// PolledFrame is the client-facing shape of one session event: control
// fields plus the raw output bytes carried alongside the frame.
type PolledFrame struct {
	Op    string `json:"op"`
	Exit  int32  `json:"exit,omitempty"`
	Error string `json:"error,omitempty"`
	Data  []byte `json:"data,omitempty"`
}

type brokerSession struct {
	id          string
	key         string
	deviceID    string
	route       string
	epoch       string
	outs        chan protocol.Message // from the endpoint toward the poller
	closed      bool
	closing     bool // close requested; endpoint completion is still pending
	closeSent   bool
	closedAt    time.Time
	closeReason string
	terminal    *protocol.Message // retained independently of the bounded output queue
	ended       chan struct{}
	pollMu      sync.Mutex
	lastPoll    time.Time
	dropped     int64
}

const defaultSessionIdleTimeout = 30 * time.Minute

// sessionIdleBound is the idle bound the relay sweep actually uses: the
// configured value when one is set, the documented default otherwise. It is a
// method rather than a constant so that a rehearsal can shrink the bound, and so
// the capacity read, the ceiling refusal and the sweep can never disagree about
// which number is in force.
func (h *Host) sessionIdleBound() time.Duration {
	if h.cfg.SessionIdleSeconds > 0 {
		return time.Duration(h.cfg.SessionIdleSeconds) * time.Second
	}
	return defaultSessionIdleTimeout
}

// idlePhrase renders the bound the way an operator reads it in a refusal: the
// unit follows the magnitude, so a sub-minute rehearsal bound is not reported as
// "0 minutes idle".
func idlePhrase(bound time.Duration) string {
	if bound < time.Minute {
		return fmt.Sprintf("%d seconds", int(bound.Seconds()))
	}
	return fmt.Sprintf("%d minutes", int(bound.Minutes()))
}

func (h *Host) createSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceID string `json:"device_id"`
		Route    string `json:"route"`
		Profile  string `json:"profile"`
		Shell    string `json:"shell,omitempty"`
		Cols     int32  `json:"cols"`
		Rows     int32  `json:"rows"`
	}
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); e != nil {
		fail(w, 400, errors.New("invalid session request"))
		return
	}
	if req.DeviceID == "" || req.Route == "" || req.Profile == "" || req.Cols <= 0 || req.Rows <= 0 {
		fail(w, 400, errors.New("EXPLICIT_TARGET_REQUIRED: device, route, profile, cols and rows"))
		return
	}
	key := deviceKey(req.DeviceID, req.Route)
	c := h.conns[key]
	if !c.online(time.Now().UTC()) {
		fail(w, 409, errors.New("DEVICE_OFFLINE: terminal sessions need a live ready stream"))
		return
	}
	d, e := h.loadDevice(req.DeviceID, req.Route)
	if e != nil {
		fail(w, 404, errors.New("device not found"))
		return
	}
	if d.Revoked || d.Profile != req.Profile || !protocol.CapabilityAllowed(d.Capabilities, "terminal") {
		fail(w, 403, errors.New("PERMISSION_DENIED: profile mismatch, revoked device, or terminal capability not granted"))
		return
	}
	h.gcSessions()
	if len(h.sessions) >= maxSessions {
		// The refusal carries the accounting, because the operator's next
		// question is why the visible list looks shorter than the table.
		fail(w, 429, fmt.Errorf("RESOURCE_LIMIT: broker session table full (%d/%d held, %d closed and awaiting a poller's drain; a closed session frees its slot when a poller drains it or after %s idle following observed completion)", len(h.sessions), maxSessions, h.awaitingDrain(), idlePhrase(h.sessionIdleBound())))
		return
	}
	s := &brokerSession{id: ID(), key: key, deviceID: req.DeviceID, route: req.Route, epoch: c.epoch, outs: make(chan protocol.Message, 256), ended: make(chan struct{}), lastPoll: time.Now().UTC()}
	h.sessions[s.id] = s
	frame := protocol.SessionFrame{ID: s.id, Op: "open", Shell: req.Shell, Cols: req.Cols, Rows: req.Rows}
	select {
	case c.out <- protocol.Message{Kind: "session", Session: &frame}:
	default:
		delete(h.sessions, s.id)
		fail(w, 429, errors.New("RESOURCE_LIMIT: device stream busy"))
		return
	}
	jsonReply(w, 201, map[string]any{"session_id": s.id, "device_id": req.DeviceID, "route": req.Route})
}

// sessionAction forwards input/resize/close toward the endpoint.
func (h *Host) sessionAction(w http.ResponseWriter, r *http.Request, op string) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/sessions/"), "/"+op)
	s := h.sessions[id]
	if s == nil || s.closed {
		fail(w, 404, errors.New("SESSION_CLOSED"))
		return
	}
	c := h.conns[s.key]
	if c == nil || c.epoch != s.epoch {
		s.finish(protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: id, Op: "closed", Exit: -1, Error: "SESSION_LOST: device stream ended"}})
		fail(w, 409, errors.New("SESSION_LOST: device stream ended"))
		return
	}
	if op == "close" {
		h.requestSessionClose(s, "")
		jsonReply(w, 200, map[string]any{"session_id": s.id, "closing": true})
		return
	}
	if s.closing {
		fail(w, 409, errors.New("SESSION_CLOSING: endpoint termination is pending"))
		return
	}
	var body struct {
		Data []byte `json:"data,omitempty"`
		Cols int32  `json:"cols,omitempty"`
		Rows int32  `json:"rows,omitempty"`
	}
	if r.Body != nil && r.Body != http.NoBody {
		if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<17)).Decode(&body); e != nil {
			fail(w, 400, errors.New("invalid session payload"))
			return
		}
	}
	frame := protocol.SessionFrame{ID: s.id, Op: op, Cols: body.Cols, Rows: body.Rows}
	msg := protocol.Message{Kind: "session", Session: &frame, Data: body.Data}
	select {
	case c.out <- msg:
	default:
		fail(w, 429, errors.New("RESOURCE_LIMIT: device stream busy"))
		return
	}
	jsonReply(w, 200, map[string]any{"session_id": s.id})
}

// routeSession runs under the global lock from the device receive loop.
func (h *Host) routeSession(key string, m protocol.Message) error {
	s := h.sessions[m.Session.ID]
	if s == nil || s.key != key {
		return nil // stale or foreign frame: drop, never wedge the stream
	}
	if m.Session.Op == "closed" || (m.Session.Op == "error" && !sessionAdvisory(m.Session.Error)) {
		s.finish(m)
		return nil
	}
	if s.closed {
		return nil
	}
	select {
	case s.outs <- m:
	default:
		s.dropped++ // stalled poller sheds output, never execution
	}
	return nil
}

func sessionAdvisory(message string) bool {
	return strings.HasPrefix(message, "SESSION_INPUT_DROPPED:") || strings.HasPrefix(message, "SESSION_RESIZE_FAILED:")
}

// finish is called under h.mu. Final status must not compete with output for
// queue capacity, and must survive until all earlier output has been polled.
func (s *brokerSession) finish(m protocol.Message) {
	if s.closed {
		return
	}
	s.closed = true
	s.closedAt = time.Now().UTC()
	if m.Session.Error != "" {
		s.closeReason = m.Session.Error
	} else if s.closeReason != "" {
		frame := *m.Session
		frame.Error = s.closeReason
		m.Session = &frame
	}
	s.terminal = &m
	if s.ended != nil {
		close(s.ended)
	}
}

// pollSession is served outside the global handler lock: it must be able to
// wait for output while device streams keep mutating state.
func (h *Host) pollSession(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/sessions/"), "/poll")
	wait := 5 * time.Second
	if q := r.URL.Query().Get("wait"); q != "" {
		if d, e := time.ParseDuration(q); e == nil && d > 0 && d <= 30*time.Second {
			wait = d
		}
	}
	h.mu.Lock()
	s := h.sessions[id]
	if s != nil {
		s.lastPoll = time.Now().UTC()
	}
	h.mu.Unlock()
	if s == nil {
		fail(w, 404, errors.New("SESSION_CLOSED"))
		return
	}
	s.pollMu.Lock()
	defer s.pollMu.Unlock()
	h.mu.Lock()
	if h.sessions[id] != s {
		h.mu.Unlock()
		fail(w, 404, errors.New("SESSION_CLOSED"))
		return
	}
	h.mu.Unlock()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	var out []PolledFrame
	collect := func(m protocol.Message) {
		out = append(out, PolledFrame{Op: m.Session.Op, Exit: m.Session.Exit, Error: m.Session.Error, Data: m.Data})
	}
collect:
	for len(out) < 128 {
		select {
		case m := <-s.outs:
			collect(m)
			if len(out) >= 128 {
				break collect
			}
		case <-r.Context().Done():
			break collect
		case <-deadline.C:
			break collect
		case <-s.ended:
			// Completion can wake an empty poll; drain preceding output first.
			for len(out) < 128 {
				select {
				case m := <-s.outs:
					collect(m)
				default:
					break collect
				}
			}
			break collect
		}
		if len(out) > 0 {
			// Batch briefly for one more quiet moment, then return.
			quiet := time.NewTimer(15 * time.Millisecond)
			for len(out) < 128 {
				select {
				case m := <-s.outs:
					collect(m)
					quiet.Reset(15 * time.Millisecond)
				case <-quiet.C:
					quiet.Stop()
					break collect
				case <-r.Context().Done():
					quiet.Stop()
					break collect
				case <-deadline.C:
					quiet.Stop()
					break collect
				}
			}
			quiet.Stop()
			break collect
		}
	}
	h.mu.Lock()
	closed := s.closed && len(s.outs) == 0 && len(out) < 128
	if closed {
		if s.terminal != nil {
			collect(*s.terminal)
		}
		delete(h.sessions, id)
	}
	dropped := s.dropped
	reason := s.closeReason
	h.mu.Unlock()
	jsonReply(w, 200, map[string]any{"frames": out, "closed": closed, "dropped_output": dropped, "reason": reason})
}

// closeDeviceSessions ends every session bound to one device stream.
func (h *Host) closeDeviceSessions(key string) {
	for id, s := range h.sessions {
		if s.key != key {
			continue
		}
		frame := protocol.SessionFrame{ID: id, Op: "closed", Exit: -1, Error: "SESSION_LOST: device stream ended"}
		s.finish(protocol.Message{Kind: "session", Session: &frame})
	}
}

// maxSessions bounds the broker's terminal relay table. Each entry pins a
// live or draining device stream, so the ceiling is admission control, not
// presentation.
const maxSessions = 64

// sessionCapacity reports the relay accounting behind an operator decision.
func (h *Host) sessionCapacity() protocol.SessionCapacity {
	return protocol.SessionCapacity{Capacity: maxSessions, InUse: len(h.sessions), AwaitingDrain: h.awaitingDrain(), Available: maxSessions - len(h.sessions), IdleTimeoutSeconds: int(h.sessionIdleBound().Seconds())}
}

// awaitingDrain counts entries that are closed but not yet observed dead by a
// poller: they occupy a slot without appearing in the live list.
func (h *Host) awaitingDrain() int {
	n := 0
	for _, s := range h.sessions {
		if s.closed {
			n++
		}
	}
	return n
}

// requestSessionClose retains ownership even when the device stream is busy.
// A close response means requested; only the endpoint's terminal frame confirms
// completion. The sweep retries unsent requests without replaying input.
func (h *Host) requestSessionClose(s *brokerSession, reason string) {
	if s.closed {
		return
	}
	if !s.closing {
		s.closing = true
		s.closeReason = reason
	}
	c := h.conns[s.key]
	if c == nil || c.epoch != s.epoch {
		s.finish(protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: s.id, Op: "closed", Exit: -1, Error: "SESSION_LOST: device stream ended"}})
		return
	}
	if !s.closeSent {
		select {
		case c.out <- protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: s.id, Op: "close"}}:
			s.closeSent = true
		default: // preserve the pending request and retry on the next sweep
		}
	}
}

// gcSessions requests termination of idle shells and retains their final
// observation for a separate bounded drain interval. It never drops a live
// session's control record to make space for another session.
func (h *Host) gcSessions() {
	now := time.Now().UTC()
	for id, s := range h.sessions {
		if s.closed {
			if !s.closedAt.IsZero() && now.Sub(s.closedAt) > h.sessionIdleBound() {
				delete(h.sessions, id)
			}
			continue
		}
		if s.closing || now.Sub(s.lastPoll) > h.sessionIdleBound() {
			h.requestSessionClose(s, "SESSION_IDLE_TIMEOUT")
		}
	}
}

func (h *Host) sweepSessions(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		h.mu.Lock()
		h.gcSessions()
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// listSessions is a read-only operator view of live terminal sessions:
// never durable, so visibility matters — it shows what an attached
// client is driving and whether output or keystrokes were shed.
func (h *Host) listSessions() []protocol.SessionStatus {
	out := make([]protocol.SessionStatus, 0, len(h.sessions))
	for _, s := range h.sessions {
		if s.closed {
			// awaiting a poller's observation of death, not a live shell
			continue
		}
		out = append(out, protocol.SessionStatus{
			SessionID:     s.id,
			DeviceID:      s.deviceID,
			Route:         s.route,
			IdleSeconds:   int64(time.Since(s.lastPoll).Seconds()),
			DroppedOutput: s.dropped,
			Outstanding:   len(s.outs),
			Closed:        s.closed,
			Closing:       s.closing,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IdleSeconds < out[j].IdleSeconds })
	return out
}
