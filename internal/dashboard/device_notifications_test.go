package dashboard

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestNotificationAdmissionAndRecovery(t *testing.T) {
	d := adminDevice()
	d.Notification = &protocol.NotificationStatus{Available: true, SessionID: strings.Repeat("a", 32), Updated: time.Now().Add(-time.Second)}
	b := &deviceBroker{device: d}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	payload := map[string]any{"device_id": d.ID, "route": d.Route, "profile": d.Profile, "identity_key": deviceIdentity(d), "request_id": "notification-once", "notification_session": d.Notification.SessionID, "notification_title": "Tendril <notice>", "notification_message": "Literal <b>& text\nNo action attached."}
	body := func() string { raw, _ := json.Marshal(payload); return string(raw) }
	for _, tc := range []struct {
		name   string
		change func(*protocol.Device)
	}{
		{"offline", func(d *protocol.Device) { d.Online = false }},
		{"revoked", func(d *protocol.Device) { d.Revoked = true }},
		{"no-exec", func(d *protocol.Device) { d.Capabilities = nil }},
		{"old-agent", func(d *protocol.Device) { d.Notification = nil }},
		{"stale-status", func(d *protocol.Device) {
			n := *d.Notification
			n.Updated = time.Now().Add(-time.Minute)
			d.Notification = &n
		}},
		{"new-session", func(d *protocol.Device) {
			n := *d.Notification
			n.SessionID = strings.Repeat("b", 32)
			d.Notification = &n
		}},
		{"new-identity", func(d *protocol.Device) { d.Identity.UID = "different" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.device = d
			tc.change(&b.device)
			r := request(s, "POST", "/api/device-notification", body(), browserHeaders(csrf), cookie)
			if r.Code != 409 || len(b.submitted) != 0 {
				t.Fatalf("rejected target reached broker: %d %s", r.Code, r.Body.String())
			}
		})
	}
	b.device = d
	if r := request(s, "GET", "/api/device-detail?device_id=fixture&route=native&profile=machine-admin", "", nil, cookie); r.Code != 200 || !strings.Contains(r.Body.String(), `"notification_action"`) || len(b.submitted) != 0 {
		t.Fatal("opening details changed the device", r.Body.String())
	}
	for _, field := range []string{"url", "executable", "queue_if_offline"} {
		payload[field] = "must-reject"
		r := request(s, "POST", "/api/device-notification", body(), browserHeaders(csrf), cookie)
		delete(payload, field)
		if r.Code != 400 || len(b.submitted) != 0 {
			t.Fatalf("unexpected field accepted: %s", field)
		}
	}
	if r := request(s, "POST", "/api/device-notification", body(), browserHeaders("wrong"), cookie); r.Code != 403 {
		t.Fatal("CSRF bypass")
	}
	r := request(s, "POST", "/api/device-notification", body(), browserHeaders(csrf), cookie)
	if r.Code != 202 || len(b.submitted) != 1 {
		t.Fatal(r.Body.String())
	}
	req := b.submitted[0]
	if req.Operation != "notification.send" || req.NotificationMessage != payload["notification_message"] || req.NotificationTitle != payload["notification_title"] || req.NotificationSession != d.Notification.SessionID || req.RequestID != "notification-once" || req.QueueIfOffline || req.Executable != "" {
		t.Fatalf("notification envelope changed: %+v", req)
	}
	b.submitError = errors.New("accepted reply lost")
	r = request(s, "POST", "/api/device-notification", body(), browserHeaders(csrf), cookie)
	if r.Code != 502 || !strings.Contains(r.Body.String(), `"outcome_uncertain":true`) || !strings.Contains(r.Body.String(), "notification-once") {
		t.Fatal("recovery handle lost", r.Body.String())
	}
}
