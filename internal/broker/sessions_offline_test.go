package broker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Terminal sessions are deliberately not durable: there is no queued open and
// no route fallback. A device with no live, ready stream must therefore be
// refused at open with the exact 409 DEVICE_OFFLINE contract, before the
// device record or its grants are even consulted. Window T3 of
// scripts/lab/terminal-sessions-drill.sh exercises this against real
// processes; this check drives createSession directly and pairs the refusal
// with a positive control, because a refusal test can otherwise pass simply
// because the fixture never admits anything.
func TestSessionOpenRequiresLiveReadyStream(t *testing.T) {
	h := fixture(t)
	for _, d := range []protocol.Device{
		{ID: "dev-term", Route: "native", Profile: "operator", Name: "term", Capabilities: []string{"terminal"}},
		{ID: "dev-noterm", Route: "native", Profile: "operator", Name: "noterm", Capabilities: []string{"exec"}},
	} {
		if e := h.saveDevice(d); e != nil {
			t.Fatal(e)
		}
	}
	request := func(deviceID string) map[string]any {
		return map[string]any{"device_id": deviceID, "route": "native", "profile": "operator", "cols": 80, "rows": 24}
	}
	const refusal = `{"error":"DEVICE_OFFLINE: terminal sessions need a live ready stream"}`

	refused := func(deviceID, situation string) {
		t.Helper()
		rec := apiRequest(t, h, "/v1/sessions", request(deviceID), true)
		if rec.Code != 409 {
			t.Fatalf("%s: want 409 DEVICE_OFFLINE, got %d %s", situation, rec.Code, rec.Body.String())
		}
		if got := strings.TrimSpace(rec.Body.String()); got != refusal {
			t.Fatalf("%s: refusal body changed: want %s, got %s", situation, refusal, got)
		}
		h.mu.Lock()
		held := len(h.sessions)
		h.mu.Unlock()
		if held != 0 {
			t.Fatalf("%s: refusal retained %d session(s)", situation, held)
		}
	}

	// No connection is registered for the device at all.
	refused("dev-term", "no stream")
	// The gate precedes the device-record load: an unknown device is offline,
	// not "device not found" (which is the later 404).
	refused("dev-absent", "unregistered device with no stream")
	// The gate also precedes the grant check: a device without the terminal
	// capability still reports offline while it has no ready stream.
	refused("dev-noterm", "offline device without the terminal capability")

	// A stream that is connected but has not sent its ready handshake has
	// ready == false, so it is refused with the same contract. That is
	// deliberate: the session really would have nowhere to go.
	cc := mtlsStreamsFixture(t, h, "dev-term", "native")
	stream, e := protocol.Connect(context.Background(), cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-term", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	welcome, e := protocol.Recv(stream)
	if e != nil || welcome.Kind != "welcome" {
		t.Fatalf("welcome: %v %+v", e, welcome)
	}
	refused("dev-term", "connected but not ready")

	// Positive control: the same request, same fixture, admitted once the
	// endpoint announces readiness. If this never turns 201 the refusals above
	// prove nothing about the gate.
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: welcome.Epoch}); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	var rec = apiRequest(t, h, "/v1/sessions", request("dev-term"), true)
	for rec.Code != 201 {
		if time.Now().After(deadline) {
			t.Fatalf("ready stream never admitted a session: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(20 * time.Millisecond)
		rec = apiRequest(t, h, "/v1/sessions", request("dev-term"), true)
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if e = json.Unmarshal(rec.Body.Bytes(), &created); e != nil || created.SessionID == "" {
		t.Fatalf("admitted session body: %v %s", e, rec.Body.String())
	}
	h.mu.Lock()
	held := len(h.sessions)
	h.mu.Unlock()
	if held != 1 {
		t.Fatalf("admission after ready registered %d sessions, want 1", held)
	}
}
