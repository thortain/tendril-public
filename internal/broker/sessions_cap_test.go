package broker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// docs/MVP.md states that "sessions are not durable and never replay" and
// that "further admission fails explicitly when capacity fills". The broker
// holds at most 64 terminal relays across the broker. This check pins the
// capacity refusal and drain-based slot release, distinct from stream
// backpressure. Output shedding has separate coverage.
func TestSessionTableCeilingRefusesWithItsOwnToken(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-cap", Route: "native", Profile: "operator", Name: "c", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, "dev-cap", "native")
	stream, e := protocol.Connect(context.Background(), cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-cap", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v", e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	online := false
	for i := 0; i < 50 && !online; i++ {
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		online = rec.Code == 201
		if !online {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if !online {
		t.Fatal("device stream never became ready for session admission")
	}
	// The test device consumes frames as fast as they arrive, in the
	// background: back-pressure must never masquerade as the capacity
	// refusal, and the ceiling must therefore be the refusal we observe.
	stop := make(chan struct{})
	defer close(stop)
	confirmClose := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			frame, err := protocol.Recv(stream)
			if err != nil {
				return
			}
			if frame.Session != nil && frame.Session.Op == "close" {
				select {
				case <-confirmClose:
				case <-stop:
					return
				}
				if err := protocol.Send(stream, protocol.Message{Kind: "session", Version: protocol.Version, Epoch: m.Epoch, Session: &protocol.SessionFrame{ID: frame.Session.ID, Op: "closed"}}); err != nil {
					return
				}
			}
		}
	}()
	accepted := 1
	var ids []string
	for i := 0; i < 4*64 && accepted < 64; i++ {
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		switch rec.Code {
		case 201:
			var v struct {
				SessionID string `json:"session_id"`
			}
			if e = json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
				t.Fatalf("create body: %v %s", e, rec.Body.String())
			}
			accepted++
			ids = append(ids, v.SessionID)
		default:
			t.Fatalf("unexpected admission status %d: %s", rec.Code, rec.Body.String())
		}
	}
	if accepted != 64 {
		t.Fatalf("accepted %d sessions, want the table to fill at exactly 64", accepted)
	}
	rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "RESOURCE_LIMIT: broker session table full") {
		t.Fatalf("the 65th session must be refused with the table-full token, got %d: %s", rec.Code, rec.Body.String())
	}
	// The refusal must not displace an existing session.
	if rec = apiGet(t, h, "/v1/sessions", true); strings.Count(rec.Body.String(), `"session_id"`) != 64 {
		t.Fatalf("session table visibility after refusal: %s", rec.Body.String())
	}
	// Closing a session takes it out of the operator view (listSessions skips
	// entries awaiting a poller's observation of death) but does NOT by itself
	// return the slot: capacity is released when a poller DRAINS the closed
	// frame, which is what deletes the entry. Pinning both halves keeps the
	// accounting honest - a closed-but-never-polled session occupies capacity
	// until a poller observes the close or the idle sweep reaps it.
	rec = apiRequest(t, h, "/v1/sessions/"+ids[0]+"/close", map[string]any{}, true)
	if rec.Code != 200 {
		t.Fatalf("close: %d %s", rec.Code, rec.Body.String())
	}
	if rec = apiGet(t, h, "/v1/sessions", true); strings.Count(rec.Body.String(), `"session_id"`) != 64 || !strings.Contains(rec.Body.String(), `"closing":true`) {
		t.Fatalf("pending close must remain visible until the endpoint confirms termination: %s", rec.Body.String())
	}
	if rec = apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true); rec.Code != 429 || !strings.Contains(rec.Body.String(), "broker session table full") {
		t.Fatalf("a closed session that no poller has drained must still hold its slot, got %d: %s", rec.Code, rec.Body.String())
	}
	// Requesting close is not evidence that the endpoint has ended its PTY.
	// Withhold that observation and prove the broker does not invent one.
	rec = apiGet(t, h, "/v1/sessions/"+ids[0]+"/poll?wait=10ms", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"closed":false`) {
		t.Fatalf("unconfirmed close was reported as terminal: %d %s", rec.Code, rec.Body.String())
	}
	close(confirmClose)
	// Drain the device's confirmed close to release the slot.
	rec = apiGet(t, h, "/v1/sessions/"+ids[0]+"/poll?wait=500ms", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"closed":true`) {
		t.Fatalf("poll after close should report the close: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec = apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code == 201 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("draining the closed frame never freed a slot: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}
