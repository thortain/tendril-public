package broker

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func sessionRelayFixture() (*Host, *brokerSession, *connection) {
	s := &brokerSession{id: "session", key: "device", epoch: "epoch", outs: make(chan protocol.Message, 256), ended: make(chan struct{}), lastPoll: time.Now()}
	c := &connection{epoch: "epoch", out: make(chan protocol.Message, 1)}
	return &Host{sessions: map[string]*brokerSession{s.id: s}, conns: map[string]*connection{s.key: c}}, s, c
}

type sessionPollResult struct {
	Frames  []PolledFrame `json:"frames"`
	Closed  bool          `json:"closed"`
	Dropped int64         `json:"dropped_output"`
}

func pollRelay(t *testing.T, h *Host) sessionPollResult {
	t.Helper()
	w := httptest.NewRecorder()
	h.pollSession(w, httptest.NewRequest("GET", "/v1/sessions/session/poll?wait=1s", nil))
	if w.Code != 200 {
		t.Fatalf("poll: %d %s", w.Code, w.Body.String())
	}
	var result sessionPollResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSessionOutputDrainRetainsFinalStatus(t *testing.T) {
	h, s, _ := sessionRelayFixture()
	for i := 0; i < 256; i++ {
		h.routeSession(s.key, protocol.Message{Session: &protocol.SessionFrame{ID: s.id, Op: "output"}, Data: []byte("x")})
	}
	h.routeSession(s.key, protocol.Message{Session: &protocol.SessionFrame{ID: s.id, Op: "closed", Exit: 7}})
	for batch := 0; batch < 2; batch++ {
		result := pollRelay(t, h)
		if result.Closed || len(result.Frames) != 128 {
			t.Fatalf("premature close/lost output: %+v", result)
		}
	}
	result := pollRelay(t, h)
	if !result.Closed || len(result.Frames) != 1 || result.Frames[0].Exit != 7 || result.Frames[0].Op != "closed" {
		t.Fatalf("lost terminal observation: %+v", result)
	}
	if h.sessions[s.id] != nil {
		t.Fatal("fully consumed terminal session retained")
	}
}

func TestSessionAdvisoryAndQuietPolling(t *testing.T) {
	h, s, c := sessionRelayFixture()
	for _, message := range []string{"SESSION_INPUT_DROPPED: input queue full (1 dropped)", "SESSION_RESIZE_FAILED: size refused"} {
		h.routeSession(s.key, protocol.Message{Session: &protocol.SessionFrame{ID: s.id, Op: "error", Error: message}})
		start := time.Now()
		result := pollRelay(t, h)
		if result.Closed || h.sessions[s.id] == nil || len(result.Frames) != 1 {
			t.Fatalf("advisory ended live shell: %+v", result)
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatal("available output waited for full one-second poll deadline")
		}
	}
	w := httptest.NewRecorder()
	h.sessionAction(w, httptest.NewRequest("POST", "/v1/sessions/session/close", nil), "close")
	if w.Code != 200 || (<-c.out).Session.Op != "close" || s.closed || !s.closing {
		t.Fatal("advisory prevented close or close claimed completion before acknowledgment")
	}
}

func TestIdleSessionSweepRetainsControlUntilClose(t *testing.T) {
	h, s, c := sessionRelayFixture()
	s.lastPoll = time.Now().Add(-31 * time.Minute)
	c.out <- protocol.Message{Kind: "busy"}
	h.gcSessions()
	if !s.closing || s.closeSent || h.sessions[s.id] == nil {
		t.Fatal("busy stream discarded idle shell control")
	}
	<-c.out
	// The lifecycle worker must sweep without a new session being created.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.sweepSessions(ctx); close(done) }()
	select {
	case m := <-c.out:
		if m.Session == nil || m.Session.Op != "close" {
			t.Fatal("wrong idle action")
		}
	case <-time.After(time.Second):
		t.Fatal("idle close was not sent")
	}
	cancel()
	<-done
	if !s.closing || s.closed || h.sessions[s.id] == nil {
		t.Fatal("idle close lost state before endpoint completion")
	}
	h.routeSession(s.key, protocol.Message{Session: &protocol.SessionFrame{ID: s.id, Op: "closed", Exit: 1}})
	s.closedAt = time.Now().Add(-31 * time.Minute)
	h.gcSessions()
	if h.sessions[s.id] != nil {
		t.Fatal("completed session was not reclaimed after the drain interval")
	}
}
