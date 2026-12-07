package dashboard

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestAgentUpdateAdmissionAndLostReply(t *testing.T) {
	d := adminDevice()
	d.Updater = &protocol.UpdaterStatus{Available: true, State: "ready", Updated: time.Now().UTC()}
	b := &deviceBroker{device: d}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	body, _ := json.Marshal(map[string]string{"device_id": d.ID, "route": d.Route, "profile": d.Profile, "identity_key": deviceIdentity(d), "request_id": "update-request"})
	for _, tc := range []struct {
		name   string
		change func(*protocol.Device)
	}{
		{"offline", func(d *protocol.Device) { d.Online = false }},
		{"revoked", func(d *protocol.Device) { d.Revoked = true }},
		{"wrong-profile", func(d *protocol.Device) { d.Profile = "other" }},
		{"rotated-identity", func(d *protocol.Device) { d.CredentialID = "rotated" }},
		{"no-grant", func(d *protocol.Device) { d.Capabilities = nil }},
		{"missing-supervisor", func(d *protocol.Device) { d.Updater = nil }},
		{"unavailable", func(d *protocol.Device) { d.Updater.Available = false }},
		{"checking", func(d *protocol.Device) { d.Updater.State = "checking" }},
		{"stale", func(d *protocol.Device) { d.Updater.Updated = time.Now().Add(-time.Minute) }},
		{"future", func(d *protocol.Device) { d.Updater.Updated = time.Now().Add(time.Minute) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.device = d
			u := *d.Updater
			b.device.Updater = &u
			tc.change(&b.device)
			r := request(s, "POST", "/api/device-update", string(body), browserHeaders(csrf), cookie)
			if r.Code < 400 || len(b.submitted) != 0 {
				t.Fatal("unsafe update dispatched", r.Code, r.Body.String())
			}
		})
	}
	b.device = d
	if r := request(s, "POST", "/api/device-update", string(body), browserHeaders("wrong"), cookie); r.Code != 403 {
		t.Fatal("CSRF bypass")
	}
	// The browser cannot replace the configured trust source or choose a command.
	for _, extra := range []string{`"feed":"https://example.invalid/release"`, `"executable":"arbitrary"`, `"queue_if_offline":true`} {
		r := request(s, "POST", "/api/device-update", strings.TrimSuffix(string(body), "}")+","+extra+"}", browserHeaders(csrf), cookie)
		if r.Code != 400 {
			t.Fatal("untrusted update input admitted", r.Body.String())
		}
	}
	if len(b.submitted) != 0 {
		t.Fatal("rejected input reached the broker")
	}
	r := request(s, "POST", "/api/device-update", string(body), browserHeaders(csrf), cookie)
	if r.Code != 202 {
		t.Fatal(r.Body.String())
	}
	got := b.submitted[0]
	if got.Operation != "agent.update" || got.RequestID != "update-request" || got.DeviceID != d.ID || got.Route != d.Route || got.Profile != d.Profile || got.TimeoutMS != 30000 || got.QueueIfOffline || got.Validate() != nil {
		t.Fatalf("invalid typed update request: %+v", got)
	}
	b.submitError = errors.New("connection closed after submission")
	r = request(s, "POST", "/api/device-update", string(body), browserHeaders(csrf), cookie)
	if r.Code != 502 || !strings.Contains(r.Body.String(), `"outcome_uncertain":true`) || !strings.Contains(r.Body.String(), "update-request") {
		t.Fatal("lost reply became a claimed failure", r.Body.String())
	}
}

func TestUpdateAvailabilityIsReadOnlyAndExcludesADB(t *testing.T) {
	d := adminDevice()
	d.Route = "adb"
	d.Updater = &protocol.UpdaterStatus{Available: true, State: "ready", Updated: time.Now().UTC()}
	if deviceUpdateAction(d).Enabled {
		t.Fatal("ADB bridge offered endpoint update")
	}
	d.Route = "native"
	b := &deviceBroker{device: d}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, _, _ := connect(t, s)
	r := request(s, "GET", "/api/device-detail?device_id=fixture&route=native&profile=machine-admin", "", nil, cookie)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"update_action"`) || len(b.submitted) != 0 {
		t.Fatal("opening update details dispatched work", r.Body.String())
	}
}

func TestOfflineRecoveryRequiresFreshIndependentSupervisorAndConsent(t *testing.T) {
	d := adminDevice()
	d.Online = false
	d.Updater = &protocol.UpdaterStatus{Independent: true, RecoveryReady: true, ManualOnly: true, Available: true, State: "ready", Updated: time.Now().UTC()}
	b := &deviceBroker{device: d}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	body := map[string]any{"device_id": d.ID, "route": d.Route, "profile": d.Profile, "identity_key": deviceIdentity(d), "request_id": "recover-update"}
	submit := func() int {
		data, _ := json.Marshal(body)
		return request(s, "POST", "/api/device-update", string(data), browserHeaders(csrf), cookie).Code
	}
	if submit() != 409 || len(b.submitted) != 0 {
		t.Fatal("recovery silently inferred")
	}
	body["recover"] = true
	b.device.Updater.Independent = false
	if submit() != 409 {
		t.Fatal("stale endpoint report used for recovery")
	}
	b.device.Updater.Independent = true
	b.device.Updater.RecoveryReady = false
	if submit() != 409 {
		t.Fatal("unverified journal admitted")
	}
	b.device.Updater.RecoveryReady = true
	if submit() != 202 || len(b.submitted) != 1 || !b.submitted[0].Recover {
		t.Fatal("explicit recovery not sent")
	}
	b.device.Online = true
	if submit() != 409 {
		t.Fatal("changed connection reused recovery confirmation")
	}
}
