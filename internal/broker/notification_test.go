package broker

import (
	"github.com/thortain/tendril-public/internal/protocol"
	"testing"
	"time"
)

func TestNotificationAdmissionRequiresFreshSessionAndNoReplay(t *testing.T) {
	h, c, _ := recoveryFixture(t)
	session := "0123456789abcdef0123456789abcdef"
	d := c.device
	d.Notification = &protocol.NotificationStatus{Available: true, SessionID: session, Updated: time.Now().UTC()}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	c.ready = true
	c.lastReceived = time.Now().UTC()
	c.started = time.Now().Add(-time.Minute)
	h.conns[deviceKey(d.ID, d.Route)] = c
	r := protocol.Request{Version: protocol.Version, RequestID: ID(), DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "notification.send", NotificationSession: session, NotificationTitle: "Title", NotificationMessage: "Body", TimeoutMS: 30000}
	if w := apiRequest(t, h, "/v1/jobs", r, true); w.Code != 202 {
		t.Fatalf("fresh admission: %d %s", w.Code, w.Body.String())
	}
	r.RequestID = ID()
	r.NotificationSession = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if w := apiRequest(t, h, "/v1/jobs", r, true); w.Code != 409 {
		t.Fatalf("wrong session: %d", w.Code)
	}
	r.NotificationSession = session
	d.Notification.Updated = time.Now().Add(-time.Minute)
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	if w := apiRequest(t, h, "/v1/jobs", r, true); w.Code != 409 {
		t.Fatalf("stale session: %d", w.Code)
	}
}
func TestNotificationDisconnectNeverRedispatches(t *testing.T) {
	h, c, j := recoveryFixture(t)
	now := time.Now().UTC()
	j.Request.Operation = "notification.send"
	j.Request.Executable = ""
	j.Request.QueueIfOffline = false
	j.Request.NotificationSession = "0123456789abcdef0123456789abcdef"
	j.Request.NotificationTitle = "Title"
	j.Request.NotificationMessage = "Message"
	j.Digest = protocol.Digest(j.Request)
	j.State = "queued"
	j.Seq = 0
	j.DispatchState = "issued"
	j.Created = now.Add(-time.Minute)
	j.Expires = now.Add(time.Minute)
	if e := h.saveJob(j); e != nil {
		t.Fatal(e)
	}
	c.started = now
	if e := h.dispatch(c); e != nil {
		t.Fatal(e)
	}
	got, e := h.loadJob(j.ID)
	if e != nil || got.State != "outcome_unknown" || !got.RecoveryPending {
		t.Fatalf("unexpected: %+v %v", got, e)
	}
	select {
	case m := <-c.out:
		t.Fatalf("redispatched %+v", m)
	default:
	}
	j.State = "succeeded"
	j.Seq = 1
	if e = h.record(c, j); e != nil {
		t.Fatal(e)
	}
	got, e = h.loadJob(j.ID)
	if e != nil || got.State != "succeeded" || got.RecoveryPending {
		t.Fatalf("late observation lost: %+v %v", got, e)
	}
}
