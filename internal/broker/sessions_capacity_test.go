package broker

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// TestSessionCapacityReportsTheDrainAccounting pins the numbers behind the
// terminal ceiling. An operator who sees a short live list and a "table full"
// refusal needs the difference explained in the same place it appears: entries
// closed but not yet drained by a poller still hold a slot, and that is exactly
// what the capacity view separates.
func TestSessionCapacityReportsTheDrainAccounting(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-cap", Route: "native", Profile: "operator", Name: "c", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	c0 := readCapacity(t, h)
	if c0.Capacity != 64 || c0.InUse != 0 || c0.Available != 64 || c0.AwaitingDrain != 0 {
		t.Fatalf("empty capacity: %+v", c0)
	}
	if c0.IdleTimeoutSeconds != 1800 {
		t.Fatalf("idle bound must be part of the capacity view so an abandoned session's wait is visible: %+v", c0)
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
	// Consume the device stream in the background: back-pressure must never be
	// mistaken for capacity, and a full table must refuse with its own token.
	go func() {
		for {
			if _, e := protocol.Recv(stream); e != nil {
				return
			}
		}
	}()

	open := func() string {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
			if rec.Code == 201 {
				var v struct {
					SessionID string `json:"session_id"`
				}
				if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
					t.Fatalf("create body: %v %s", e, rec.Body.String())
				}
				return v.SessionID
			}
			if rec.Code == 429 && strings.Contains(rec.Body.String(), "device stream busy") {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			if time.Now().After(deadline) {
				t.Fatalf("open: %d %s", rec.Code, rec.Body.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	ids := []string{open(), open(), open()}
	c1 := readCapacity(t, h)
	if c1.InUse != 3 || c1.Available != 61 || c1.AwaitingDrain != 0 {
		t.Fatalf("capacity after three opens: %+v", c1)
	}
	if listed := listedCount(t, h); listed != 3 {
		t.Fatalf("live list should show three sessions, saw %d", listed)
	}

	// Close one and do NOT poll it: the entry leaves the live list but keeps
	// its slot, and the capacity view is what makes that visible.
	apiRequest(t, h, "/v1/sessions/"+ids[0]+"/close", map[string]any{}, true)
	confirmSessionClosed(h, ids[0])
	c2 := readCapacity(t, h)
	listed := listedCount(t, h)
	if c2.InUse != 3 {
		t.Fatalf("closing a session must not silently release a slot: in_use %d", c2.InUse)
	}
	if c2.AwaitingDrain != 1 {
		t.Fatalf("closed session should be counted as awaiting a poller's drain: %+v", c2)
	}
	if listed != 2 {
		t.Fatalf("live list should hide the drained-pending session, saw %d", listed)
	}
	if c2.InUse-listed != c2.AwaitingDrain {
		t.Fatalf("capacity and list disagree by %d but awaiting_drain says %d: the refusal cannot explain itself", c2.InUse-listed, c2.AwaitingDrain)
	}

	// A poller observing the close is what releases the slot.
	if rec := apiGet(t, h, "/v1/sessions/"+ids[0]+"/poll?wait=500ms", true); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"closed":true`) {
		t.Fatalf("poll must surface the close: %d %s", rec.Code, rec.Body.String())
	}
	c3 := readCapacity(t, h)
	if c3.InUse != 2 || c3.AwaitingDrain != 0 || c3.Available != 62 {
		t.Fatalf("drain must release the slot: %+v", c3)
	}

	// Refusal carries the accounting: fill the table and leave one closed
	// entry undrained, then ask for one more.
	apiRequest(t, h, "/v1/sessions/"+ids[1]+"/close", map[string]any{}, true)
	confirmSessionClosed(h, ids[1])
	for i := 0; i < 62; i++ {
		open()
	}
	full := readCapacity(t, h)
	if full.InUse != 64 || full.Available != 0 {
		t.Fatalf("expected a full table, got %+v", full)
	}
	rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cap", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 429 {
		t.Fatalf("65th open status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "RESOURCE_LIMIT: broker session table full") {
		t.Fatalf("refusal lost its token: %s", body)
	}
	if !strings.Contains(body, "64/64") || !strings.Contains(body, "1 closed and awaiting a poller's drain") {
		t.Fatalf("refusal does not carry the accounting the operator needs: %s", body)
	}
	if !strings.Contains(body, "30 minutes idle") {
		t.Fatalf("refusal omits the idle bound: %s", body)
	}
	if after := readCapacity(t, h); after.InUse != 64 {
		t.Fatalf("refused open changed the accounting: %+v", after)
	}
}

// The relay tests inject an endpoint observation; the live drill separately
// verifies process termination before a real endpoint sends this frame.
func confirmSessionClosed(h *Host, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sessions[id]; s != nil {
		h.routeSession(s.key, protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: id, Op: "closed"}})
	}
}

func readCapacity(t *testing.T, h *Host) protocol.SessionCapacity {
	t.Helper()
	rec := apiGet(t, h, "/v1/sessions/capacity", true)
	if rec.Code != 200 {
		t.Fatalf("capacity status %d: %s", rec.Code, rec.Body.String())
	}
	var c protocol.SessionCapacity
	if e := json.Unmarshal(rec.Body.Bytes(), &c); e != nil {
		t.Fatalf("capacity decode %v: %s", e, rec.Body.String())
	}
	return c
}

func listedCount(t *testing.T, h *Host) int {
	t.Helper()
	rec := apiGet(t, h, "/v1/sessions", true)
	if rec.Code != 200 {
		t.Fatalf("list status %d: %s", rec.Code, rec.Body.String())
	}
	var v struct {
		Sessions []protocol.SessionStatus `json:"sessions"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
		t.Fatalf("list decode %v: %s", e, rec.Body.String())
	}
	return len(v.Sessions)
}

// TestSessionBackpressureRefusals pin the RESOURCE_LIMIT: device stream busy
// path. The capacity test above only *retries* on that token, so the refusal
// itself - and the hygiene that must come with it - had no assertion anywhere.
// Two things matter to an operator here: a refused open must not consume a
// relay slot (otherwise back-pressure quietly fills the table), and a refused
// input must not damage the session it refused. The saturated stream is built
// directly rather than raced against a live endpoint, so the refusal is
// deterministic instead of timing-dependent.
func TestSessionBackpressureRefusals(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-bp", Route: "native", Profile: "operator", Name: "bp", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	key := deviceKey("dev-bp", "native")
	saturated := make(chan protocol.Message, 1)
	saturated <- protocol.Message{Kind: "hello"} // the only slot is taken: the next send must fail
	h.mu.Lock()
	h.conns[key] = &connection{epoch: "ep-bp", device: protocol.Device{ID: "dev-bp", Route: "native", Profile: "operator"}, out: saturated, stop: make(chan struct{}), ready: true, lastReceived: time.Now().UTC()}
	h.mu.Unlock()

	rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-bp", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "RESOURCE_LIMIT: device stream busy") {
		t.Fatalf("open on a saturated stream: want 429 device stream busy, got %d %s", rec.Code, rec.Body.String())
	}
	// The refused open must not leave a slot held.
	c1 := readCapacity(t, h)
	if c1.InUse != 0 || c1.Available != 64 || c1.AwaitingDrain != 0 {
		t.Fatalf("a refused open must not consume a relay slot: %+v", c1)
	}
	if listed := listedCount(t, h); listed != 0 {
		t.Fatalf("a refused open left %d session(s) in the live table", listed)
	}

	// Make room: the refusal was back-pressure, not a broken admission path, so
	// the very next open must succeed and consume exactly one slot.
	<-saturated
	rec = apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-bp", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 201 {
		t.Fatalf("open after the stream drained: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &created); e != nil || created.SessionID == "" {
		t.Fatalf("create body: %v %s", e, rec.Body.String())
	}
	if c2 := readCapacity(t, h); c2.InUse != 1 || c2.Available != 63 {
		t.Fatalf("the admitted open should hold exactly one slot: %+v", c2)
	}

	// Input under back-pressure: refused with its own token, and the session is
	// untouched - not dropped, not marked closed, still holding its slot.
	// The admitted open's own frame is what fills the one-slot stream; asserting
	// that here keeps the input refusal below from passing vacuously (and a
	// second blocking send would deadlock the test - no one drains this stream).
	if len(saturated) != cap(saturated) {
		t.Fatalf("fixture: the device stream is not saturated (len %d cap %d) - the input refusal would prove nothing", len(saturated), cap(saturated))
	}
	rec = apiRequest(t, h, "/v1/sessions/"+created.SessionID+"/input", map[string]any{"data": "bHMK"}, true)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "RESOURCE_LIMIT: device stream busy") {
		t.Fatalf("input on a saturated stream: want 429 device stream busy, got %d %s", rec.Code, rec.Body.String())
	}
	if c3 := readCapacity(t, h); c3.InUse != 1 {
		t.Fatalf("a refused input changed the relay accounting: %+v", c3)
	}
	if listed := listedCount(t, h); listed != 1 {
		t.Fatalf("a refused input dropped or closed the session (live list %d)", listed)
	}
	<-saturated
	rec = apiRequest(t, h, "/v1/sessions/"+created.SessionID+"/input", map[string]any{"data": "bHMK"}, true)
	if rec.Code != 200 {
		t.Fatalf("input after the stream drained: %d %s", rec.Code, rec.Body.String())
	}
}

// A late poller must still learn why its idle session ended. Observed
// completion starts a separate drain-retention window, rather than deleting
// the control record based on the old last-poll timestamp.
func TestIdleCompletionRetainsReasonUntilDrained(t *testing.T) {
	h, session, conn := sessionRelayFixture()
	session.lastPoll = time.Now().Add(-31 * time.Minute)
	h.gcSessions()
	if !session.closing || session.closed || (<-conn.out).Session.Op != "close" {
		t.Fatal("idle close was not requested")
	}
	if listed := h.listSessions(); len(listed) != 1 || !listed[0].Closing {
		t.Fatal("pending close disappeared")
	}
	confirmSessionClosed(h, session.id)
	h.gcSessions()
	if h.sessions[session.id] == nil {
		t.Fatal("completion was deleted before its drain interval")
	}
	result := pollRelay(t, h)
	if !result.Closed || len(result.Frames) != 1 || result.Frames[0].Error != "SESSION_IDLE_TIMEOUT" {
		t.Fatalf("lost idle reason: %+v", result)
	}
}

// TestOutputShedIsCountedAndForeignFramesIgnored pins the only signal an
// operator gets that a terminal was lossy: routeSession sheds output to a
// stalled poller and counts it, and the live list plus the poll reply both
// report that count. Nothing asserted on it before. It also pins the guard
// beside it - a frame naming one session arriving on another device's stream
// is ignored, not spliced in, and an unknown id does not wedge the stream.
func TestOutputShedIsCountedAndForeignFramesIgnored(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-shed", Route: "native", Profile: "operator", Name: "s", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	if e := h.saveDevice(protocol.Device{ID: "dev-other", Route: "native", Profile: "operator", Name: "o", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"dev-shed", "dev-other"} {
		h.mu.Lock()
		h.conns[deviceKey(id, "native")] = &connection{epoch: "ep-" + id, device: protocol.Device{ID: id, Route: "native", Profile: "operator"}, out: make(chan protocol.Message, 8), stop: make(chan struct{}), ready: true, lastReceived: time.Now().UTC()}
		h.mu.Unlock()
	}
	open := func(dev string) string {
		t.Helper()
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": dev, "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code != 201 {
			t.Fatalf("open %s: %d %s", dev, rec.Code, rec.Body.String())
		}
		var v struct {
			SessionID string `json:"session_id"`
		}
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
			t.Fatalf("open %s body: %v %s", dev, e, rec.Body.String())
		}
		return v.SessionID
	}
	a := open("dev-shed")
	b := open("dev-other")

	h.mu.Lock()
	sa := h.sessions[a]
	if sa == nil {
		h.mu.Unlock()
		t.Fatal("session A missing")
	}
	bufCap := cap(sa.outs) // the queue that back-pressures a stalled poller
	h.mu.Unlock()
	if bufCap != 256 {
		t.Fatalf("the session queue is no longer 256 frames - the shed arithmetic below is written against it")
	}

	type entry struct {
		SessionID   string `json:"session_id"`
		Dropped     int64  `json:"dropped_output"`
		Outstanding int    `json:"outstanding_output_frames"`
	}
	listOf := func() map[string]entry {
		t.Helper()
		rec := apiGet(t, h, "/v1/sessions", true)
		if rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		var v struct {
			Sessions []entry `json:"sessions"`
		}
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
			t.Fatalf("list body: %v %s", e, rec.Body.String())
		}
		m := map[string]entry{}
		for _, s := range v.Sessions {
			m[s.SessionID] = s
		}
		return m
	}
	// Foreign frames first, while A's queue is empty: a splice would then be
	// visible as a frame rather than as a shed count against a full queue.
	h.mu.Lock()
	for _, m := range []protocol.Message{
		{Kind: "session", Session: &protocol.SessionFrame{ID: a, Op: "output"}, Data: []byte("splice")},
		{Kind: "session", Session: &protocol.SessionFrame{ID: "no-such-session", Op: "output"}, Data: []byte("ghost")},
	} {
		if e := h.routeSession(deviceKey("dev-other", "native"), m); e != nil {
			h.mu.Unlock()
			t.Fatalf("routeSession foreign: %v", e)
		}
	}
	h.mu.Unlock()
	if li := listOf(); li[a].Outstanding != 0 || li[a].Dropped != 0 {
		t.Fatalf("a frame naming session A, arriving on another device's stream, was spliced into A: %+v", li[a])
	}

	total := bufCap + 44
	wantDropped := int64(total - bufCap)
	h.mu.Lock()
	for i := 0; i < total; i++ {
		if e := h.routeSession(deviceKey("dev-shed", "native"), protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: a, Op: "output"}, Data: []byte("x")}); e != nil {
			h.mu.Unlock()
			t.Fatalf("routeSession: %v", e)
		}
	}
	h.mu.Unlock()

	li := listOf()
	if li[a].Outstanding != bufCap {
		t.Fatalf("session A should hold a full queue of %d frames, got %d", bufCap, li[a].Outstanding)
	}
	if li[a].Dropped != wantDropped {
		t.Fatalf("the shed frames must be counted for the operator: dropped_output=%d, want %d", li[a].Dropped, wantDropped)
	}
	if li[b].Outstanding != 0 || li[b].Dropped != 0 {
		t.Fatalf("frames from another device's stream reached session B: %+v", li[b])
	}

	rec := apiGet(t, h, "/v1/sessions/"+a+"/poll?wait=100ms", true)
	if rec.Code != 200 {
		t.Fatalf("poll A: %d %s", rec.Code, rec.Body.String())
	}
	var p1 struct {
		Frames []struct {
			Op string `json:"op"`
		} `json:"frames"`
		Dropped int64 `json:"dropped_output"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &p1); e != nil {
		t.Fatalf("poll body: %v %s", e, rec.Body.String())
	}
	if p1.Dropped != wantDropped {
		t.Fatalf("the poll reply must carry the shed count too, got %d", p1.Dropped)
	}
	if len(p1.Frames) != 128 {
		t.Fatalf("a poll returns at most 128 frames, got %d", len(p1.Frames))
	}
	rec = apiGet(t, h, "/v1/sessions/"+a+"/poll?wait=100ms", true)
	if e := json.Unmarshal(rec.Body.Bytes(), &p1); e != nil {
		t.Fatalf("second poll body: %v %s", e, rec.Body.String())
	}
	if p1.Dropped != wantDropped || len(p1.Frames) != bufCap-128 {
		t.Fatalf("the second poll should hand over the remaining %d frames with the same shed count: got %d frames, dropped %d", bufCap-128, len(p1.Frames), p1.Dropped)
	}
	if li := listOf(); li[a].Outstanding != 0 {
		t.Fatalf("a poller catching up must empty the queue, still holding %d", li[a].Outstanding)
	}
	// Shedding output never costs the operator the session or its slot.
	if rec := apiRequest(t, h, "/v1/sessions/"+a+"/input", map[string]any{"data": "bHMK"}, true); rec.Code != 200 {
		t.Fatalf("the session should still accept input after shedding output: %d %s", rec.Code, rec.Body.String())
	}
	if c := readCapacity(t, h); c.InUse != 2 {
		t.Fatalf("shedding must not change relay accounting: %+v", c)
	}
}

// TestDeviceLossEndsItsSessionsAndHoldsTheirSlots pins what an endpoint
// disappearing does to the terminals riding that stream. Three separate things
// matter here and none was asserted: the sessions are ended rather than left
// live; they are ended with a reason distinct from an idle timeout or a user
// close; and ending them does not quietly free their slots, which is the same
// accounting rule the ceiling refusal relies on. Sessions on other device
// streams must be untouched.
func TestDeviceLossEndsItsSessionsAndHoldsTheirSlots(t *testing.T) {
	h := fixture(t)
	for _, id := range []string{"dev-drop", "dev-keep"} {
		if e := h.saveDevice(protocol.Device{ID: id, Route: "native", Profile: "operator", Name: id, Capabilities: []string{"terminal"}}); e != nil {
			t.Fatal(e)
		}
		h.mu.Lock()
		h.conns[deviceKey(id, "native")] = &connection{epoch: "ep-" + id, device: protocol.Device{ID: id, Route: "native", Profile: "operator"}, out: make(chan protocol.Message, 8), stop: make(chan struct{}), ready: true, lastReceived: time.Now().UTC()}
		h.mu.Unlock()
	}
	open := func(dev string) string {
		t.Helper()
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": dev, "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code != 201 {
			t.Fatalf("open %s: %d %s", dev, rec.Code, rec.Body.String())
		}
		var v struct {
			SessionID string `json:"session_id"`
		}
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
			t.Fatalf("open %s body: %v %s", dev, e, rec.Body.String())
		}
		return v.SessionID
	}
	prompt := open("dev-drop") // a poller keeping up
	stalled := open("dev-drop")
	stay := open("dev-keep")

	h.mu.Lock()
	ss := h.sessions[stalled]
	if ss == nil {
		h.mu.Unlock()
		t.Fatal("session missing")
	}
	for i := 0; i < cap(ss.outs); i++ {
		ss.outs <- protocol.Message{Kind: "session", Session: &protocol.SessionFrame{ID: stalled, Op: "output"}}
	}
	h.mu.Unlock()

	h.mu.Lock()
	h.closeDeviceSessions(deviceKey("dev-drop", "native"))
	h.mu.Unlock()

	c1 := readCapacity(t, h)
	if c1.InUse != 3 {
		t.Fatalf("a lost device must not silently free relay slots: %+v", c1)
	}
	if c1.AwaitingDrain != 2 {
		t.Fatalf("both sessions on the lost stream should be closed and awaiting a poller: %+v", c1)
	}
	if listed := listedCount(t, h); listed != 1 {
		t.Fatalf("sessions on a lost device stream must not be listed live, live=%d", listed)
	}
	if li := apiGet(t, h, "/v1/sessions", true); !strings.Contains(li.Body.String(), stay) {
		t.Fatalf("the session on the surviving stream was ended too: %s", li.Body.String())
	}

	rec := apiGet(t, h, "/v1/sessions/"+prompt+"/poll?wait=200ms", true)
	if rec.Code != 200 {
		t.Fatalf("poll the lost session: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "SESSION_LOST: device stream ended") {
		t.Fatalf("a poller with room must be told why the session ended: %s", rec.Body.String())
	}
	if c2 := readCapacity(t, h); c2.InUse != 2 || c2.AwaitingDrain != 1 {
		t.Fatalf("the poller observing the death is what releases the slot: %+v", c2)
	}

	// All buffered output precedes the terminal observation. The separate
	// reason survives a full output queue, and no trailing page is discarded.
	for page := 0; page < 3; page++ {
		rec = apiGet(t, h, "/v1/sessions/"+stalled+"/poll?wait=20ms", true)
		var body struct {
			Frames  []PolledFrame `json:"frames"`
			Closed  bool          `json:"closed"`
			Dropped int64         `json:"dropped_output"`
			Reason  string        `json:"reason"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatal("poll failed")
		}
		if body.Reason != "SESSION_LOST: device stream ended" || body.Dropped != 0 {
			t.Fatal("lost terminal reason or invented loss")
		}
		if page < 2 {
			if body.Closed || len(body.Frames) != 128 {
				t.Fatal("output truncated before terminal observation")
			}
		} else if !body.Closed || len(body.Frames) != 1 || body.Frames[0].Op != "closed" {
			t.Fatal("final observation missing")
		}
	}

	if c3 := readCapacity(t, h); c3.InUse != 1 || c3.AwaitingDrain != 0 {
		t.Fatalf("only the surviving stream's session should remain: %+v", c3)
	}
}

// TestDeviceStreamEndActuallyEndsItsSessions pins the trigger, not just the
// helper: the device receive loop must call closeDeviceSessions when the
// stream ends, so an operator is never left looking at a live session on a
// device that is gone.
func TestDeviceStreamEndActuallyEndsItsSessions(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-eof", Route: "native", Profile: "operator", Name: "eof", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, "dev-eof", "native")
	ctx, cancel := context.WithCancel(context.Background())
	stream, e := protocol.Connect(ctx, cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-eof", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v", e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	go func() {
		for {
			if _, e := protocol.Recv(stream); e != nil {
				return
			}
		}
	}()
	// Wait for the broker to consider the stream ready before opening: the
	// registration is concurrent with the handshake, exactly as a real endpoint
	// reconnect is.
	var rec *httptest.ResponseRecorder
	for i := 0; i < 60; i++ {
		rec = apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-eof", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code == 201 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if rec.Code != 201 {
		t.Fatalf("open: %d %s", rec.Code, rec.Body.String())
	}
	var v struct {
		SessionID string `json:"session_id"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
		t.Fatalf("open body: %v %s", e, rec.Body.String())
	}
	id := v.SessionID

	// A poller whose request is already in flight when the stream dies.
	inflight := make(chan string, 1)
	go func() { inflight <- apiGet(t, h, "/v1/sessions/"+id+"/poll?wait=2s", true).Body.String() }()
	time.Sleep(300 * time.Millisecond)
	cancel() // the endpoint is gone
	var got string
	select {
	case got = <-inflight:
	case <-time.After(8 * time.Second):
		t.Fatal("the in-flight poll never returned")
	}
	if !strings.Contains(got, "SESSION_LOST: device stream ended") {
		t.Fatalf("a poller whose request was in flight when the stream died must still be told why: %s", got)
	}
	if !strings.Contains(got, "\"closed\":true") {
		t.Fatalf("the in-flight poll must report the session as closed: %s", got)
	}
	// The same session touched by an action after the teardown.
	recAfter := apiRequest(t, h, "/v1/sessions/"+id+"/input", map[string]any{"data": "bHMK"}, true)
	if recAfter.Code != 404 || !strings.Contains(recAfter.Body.String(), "SESSION_CLOSED") {
		t.Fatalf("an action on the dead id: want 404 SESSION_CLOSED, got %d %s", recAfter.Code, recAfter.Body.String())
	}
	if strings.Contains(recAfter.Body.String(), "SESSION_LOST") {
		t.Fatalf("the after-the-fact refusal now distinguishes device loss - this test pins the generic token, update it deliberately")
	}

	// Observed behaviour, pinned rather than assumed. A control that deleted the
	// closeDeviceSessions call initially passed, which looked like dead code -
	// the blind spot was that this test only polled afterwards. With a poll
	// already in flight the reason frame does arrive, so the accurate claim is
	// narrower: the reason reaches a poller only at the instant of loss.
	// On a stream ending the
	// broker marks the sessions closed AND deletes them in the same critical
	// section (the device serve loop's defer), so their slots free without any
	// poller and the SESSION_LOST reason frame it just wrote is discarded with
	// the entry. A poller learns only that the session is gone, never why.
	gone := false
	for i := 0; i < 60; i++ {
		if c := readCapacity(t, h); c.InUse == 0 {
			gone = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !gone {
		t.Fatalf("a device whose stream ended should release its sessions without waiting for a poller: %+v", readCapacity(t, h))
	}
	if listed := listedCount(t, h); listed != 0 {
		t.Fatalf("a session on an ended stream must not be listed live: %d", listed)
	}
	if rec := apiGet(t, h, "/v1/sessions/"+id+"/poll?wait=100ms", true); rec.Code != 404 {
		t.Fatalf("the entry is already gone, so no reason can be retrieved: %d %s", rec.Code, rec.Body.String())
	}
	// Deliberately not asserted here: the teardown also stamps the stored device
	// row offline with its disconnect moment, but GET /v1/devices derives
	// `online` from the live connection table instead of that column, so this
	// API cannot show whether the stamp happened. A control that deletes the
	// stamp passes against this view - the claim belongs with a consumer that
	// reads the stored row, such as a broker restart.
}

// A saturated device stream must retain an idempotent close request. It must
// not claim the shell is gone, admit more input, or require a caller to retry.
func TestCloseWaitsForBusyStreamAndObservedTermination(t *testing.T) {
	h, session, conn := sessionRelayFixture()
	conn.out <- protocol.Message{Kind: "busy"}
	closeRequest := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.sessionAction(w, httptest.NewRequest("POST", "/v1/sessions/session/close", nil), "close")
		return w
	}
	if w := closeRequest(); w.Code != 200 || !session.closing || session.closed || session.closeSent {
		t.Fatalf("busy close lost its pending state: %s", w.Body.String())
	}
	if w := closeRequest(); w.Code != 200 {
		t.Fatal("pending close is not idempotent")
	}
	w := httptest.NewRecorder()
	h.sessionAction(w, httptest.NewRequest("POST", "/v1/sessions/session/input", nil), "input")
	if w.Code != 409 || !strings.Contains(w.Body.String(), "SESSION_CLOSING") {
		t.Fatal("closing session accepted more input")
	}
	<-conn.out
	h.gcSessions()
	if m := <-conn.out; m.Session.Op != "close" || m.Session.ID != session.id {
		t.Fatal("sweep did not retry the original close")
	}
	if session.closed || h.sessions[session.id] == nil {
		t.Fatal("delivery was confused with termination")
	}
	confirmSessionClosed(h, session.id)
	if result := pollRelay(t, h); !result.Closed {
		t.Fatal("endpoint completion not reported")
	}
}

// TestActionsOnAStaleEpochEndTheSessionWithoutAReasonFrame pins the guard that
// fires when a device re-registers before the previous stream's cleanup has run:
// the session entry outlives its epoch, and the next action on it ends the
// session. This is the ONLY place a late action still yields SESSION_LOST rather
// than the generic SESSION_CLOSED, so it is worth pinning precisely - and it is
// transient by nature, a race window rather than a steady state.
func TestActionsOnAStaleEpochEndTheSessionWithoutAReasonFrame(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-epoch", Route: "native", Profile: "operator", Name: "epoch", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	key := deviceKey("dev-epoch", "native")
	fromBroker := make(chan protocol.Message, 8)
	h.mu.Lock()
	h.conns[key] = &connection{epoch: "ep-new", device: protocol.Device{ID: "dev-epoch", Route: "native", Profile: "operator"}, out: fromBroker, stop: make(chan struct{}), ready: true, lastReceived: time.Now().UTC()}
	stale := &brokerSession{id: ID(), key: key, deviceID: "dev-epoch", route: "native", epoch: "ep-old", outs: make(chan protocol.Message, 256), lastPoll: time.Now().UTC()}
	h.sessions[stale.id] = stale
	h.mu.Unlock()
	id := stale.id

	h.mu.Lock()
	if h.sessions[id] == nil {
		h.mu.Unlock()
		t.Fatal("fixture: the stale-epoch session is not in the table")
	}
	h.mu.Unlock()

	rec := apiRequest(t, h, "/v1/sessions/"+id+"/input", map[string]any{"data": "bHMK"}, true)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "SESSION_LOST: device stream ended") {
		t.Fatalf("action on a session whose epoch is gone: want 409 SESSION_LOST with the reason, got %d %s", rec.Code, rec.Body.String())
	}
	c1 := readCapacity(t, h)
	if c1.InUse != 1 || c1.AwaitingDrain != 1 {
		t.Fatalf("that first touch should end the session and hold its slot for a poller: %+v", c1)
	}
	if li := listedCount(t, h); li != 0 {
		t.Fatalf("an ended session should leave the live list while still holding its slot: %d", li)
	}
	if len(fromBroker) != 0 {
		t.Fatalf("the refused action must not put a frame on the replacement stream: %d frame(s) queued", len(fromBroker))
	}

	// A second action now sees the generic token - the reason only ever appeared
	// on the first touch.
	rec2 := apiRequest(t, h, "/v1/sessions/"+id+"/input", map[string]any{"data": "bHMK"}, true)
	if rec2.Code != 404 || !strings.Contains(rec2.Body.String(), "SESSION_CLOSED") {
		t.Fatalf("second action: want 404 SESSION_CLOSED, got %d %s", rec2.Code, rec2.Body.String())
	}
	if strings.Contains(rec2.Body.String(), "SESSION_LOST") {
		t.Fatalf("the reason is now being repeated on every touch - this test pins it appearing once, update deliberately")
	}

	// The poller's view: the close is reported with no reason frame ever produced for it,
	// yet the reason still arrives beside `closed` - which is what #154 is about.
	// produced for it, and the entry ends on that poll.
	pr := apiGet(t, h, "/v1/sessions/"+id+"/poll?wait=1s", true)
	if pr.Code != 200 || !strings.Contains(pr.Body.String(), "\"closed\":true") {
		t.Fatalf("poll after the epoch guard fired: want 200 closed, got %d %s", pr.Code, pr.Body.String())
	}
	if !strings.Contains(pr.Body.String(), "SESSION_LOST") {
		t.Fatalf("the epoch guard reason never reaches the poller - the #154 remedy regressed")
	}
	c2 := readCapacity(t, h)
	if c2.InUse != 0 {
		t.Fatalf("the poll that reports the close should free the slot: %+v", c2)
	}
	if pr2 := apiGet(t, h, "/v1/sessions/"+id+"/poll?wait=1s", true); pr2.Code != 404 {
		t.Fatalf("poll of the ended session: want 404, got %d %s", pr2.Code, pr2.Body.String())
	}
}

// TestConfiguredIdleBoundIsWhatTheSweepAndRefusalReport pins the relay idle
// bound as a setting rather than a constant. Three things must agree about the
// number: the capacity read an operator consults, the sweep that frees a slot,
// and the refusal that promises a remedy. The load-bearing case is the second
// aged session - one second old against a two-second bound - which survives:
// that is what proves the criterion is the configured value and not the
// 30-minute default wearing a costume.
func TestConfiguredIdleBoundIsWhatTheSweepAndRefusalReport(t *testing.T) {
	h := fixture(t)
	h.cfg.SessionIdleSeconds = 2
	if e := h.saveDevice(protocol.Device{ID: "dev-cfg", Route: "native", Profile: "operator", Name: "cfg", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	roomy := make(chan protocol.Message, 64)
	h.mu.Lock()
	h.conns[deviceKey("dev-cfg", "native")] = &connection{epoch: "ep-cfg", device: protocol.Device{ID: "dev-cfg", Route: "native", Profile: "operator"}, out: roomy, stop: make(chan struct{}), ready: true, lastReceived: time.Now().UTC()}
	h.mu.Unlock()

	open := func(tag string) string {
		t.Helper()
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cfg", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code != 201 {
			t.Fatalf("open %s: %d %s", tag, rec.Code, rec.Body.String())
		}
		var v struct {
			SessionID string `json:"session_id"`
		}
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
			t.Fatalf("open %s body: %v %s", tag, e, rec.Body.String())
		}
		return v.SessionID
	}
	age := func(id string, d time.Duration) *brokerSession {
		t.Helper()
		h.mu.Lock()
		defer h.mu.Unlock()
		s := h.sessions[id]
		if s == nil {
			t.Fatalf("session %s vanished before it was aged", id)
		}
		s.lastPoll = time.Now().UTC().Add(-d)
		return s
	}

	if c := readCapacity(t, h); c.IdleTimeoutSeconds != 2 {
		t.Fatalf("the capacity read reports %d idle seconds, not the configured 2: %+v", c.IdleTimeoutSeconds, c)
	}

	gone := open("past")
	sgone := age(gone, 3*time.Second) // one second past the configured bound
	alive := open("inside")
	salive := age(alive, 1*time.Second) // comfortably inside it
	trigger := open("trigger")          // this open runs the sweep
	c := readCapacity(t, h)
	if c.InUse != 3 {
		t.Fatalf("past-bound session must hold its slot pending endpoint completion, got %+v", c)
	}
	if !sgone.closing || sgone.closed {
		t.Fatalf("the sweep ignored the configured bound and left the past-bound session live - it is using some other bound")
	}
	if salive.closed || salive.closing {
		t.Fatalf("a session one second inside the configured bound was reaped - the bound in force is shorter than configured")
	}
	if c.IdleTimeoutSeconds != 2 {
		t.Fatalf("the capacity read lost the configured bound after a sweep: %+v", c)
	}
	t.Logf("configured bound in force: %s closing, %s held, trigger %s", gone, alive, trigger)

	// The refusal an operator sees must promise the same number, in the right unit.
	h.mu.Lock()
	key := deviceKey("dev-cfg", "native")
	for len(h.sessions) < maxSessions {
		sid := ID()
		h.sessions[sid] = &brokerSession{id: sid, key: key, deviceID: "dev-cfg", route: "native", epoch: "ep-cfg", outs: make(chan protocol.Message, 4), lastPoll: time.Now().UTC()}
	}
	h.mu.Unlock()
	rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-cfg", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 429 {
		t.Fatalf("at the ceiling want 429, got %d %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !strings.Contains(body, "2 seconds idle") {
		t.Fatalf("the ceiling refusal promises a bound that is not configured: %s", body)
	}
}
