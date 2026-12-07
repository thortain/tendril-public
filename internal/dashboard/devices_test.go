package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type deviceBroker struct {
	device      protocol.Device
	submitted   []protocol.Request
	submitError error
}

func (b *deviceBroker) Call(_ context.Context, method, path string, in, out any) error {
	switch v := out.(type) {
	case *[]protocol.Device:
		*v = []protocol.Device{b.device}
	case *protocol.JobList:
		*v = protocol.JobList{}
	case *protocol.Job:
		r := in.(protocol.Request)
		b.submitted = append(b.submitted, r)
		if b.submitError != nil {
			return b.submitError
		}
		*v = protocol.Job{ID: "retained-device-job", Request: r, State: "queued"}
	}
	return nil
}
func adminDevice() protocol.Device {
	return protocol.Device{ID: "fixture", Name: "Fixture device", Route: "native", Profile: "machine-admin", Online: true, Capabilities: []string{"exec"}, Identity: protocol.Identity{OS: "windows", UID: "S-1-5-18", Account: "SYSTEM"}}
}

func TestDeviceActionFreshIdentityCapabilityAndConfirmation(t *testing.T) {
	b := &deviceBroker{device: adminDevice()}
	s, _ := New(b, "127.0.0.1:9460")
	cookie, csrf, _ := connect(t, s)
	initial := b.device
	body := func(action string, confirmed bool) string {
		p, _ := json.Marshal(map[string]any{"device_id": initial.ID, "route": initial.Route, "profile": initial.Profile, "identity_key": deviceIdentity(initial), "request_id": "power-request", "action": action, "confirmed": confirmed, "valid_until": time.Now().Unix() + 25})
		return string(p)
	}
	for _, tc := range []struct {
		name      string
		change    func(*protocol.Device)
		action    string
		confirmed bool
		code      int
	}{
		{"confirmation", func(*protocol.Device) {}, "shutdown", false, 400},
		{"offline", func(d *protocol.Device) { d.Online = false }, "shutdown", true, 409},
		{"revoked", func(d *protocol.Device) { d.Revoked = true }, "shutdown", true, 409},
		{"capability", func(d *protocol.Device) { d.Capabilities = nil }, "diagnostics", false, 409},
		{"changed-account", func(d *protocol.Device) { d.Identity.UID = "user" }, "restart", true, 409},
		{"changed-credential", func(d *protocol.Device) { d.CredentialID = "rotated" }, "restart", true, 409},
		{"unknown-action", func(*protocol.Device) {}, "arbitrary", true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.device = initial
			tc.change(&b.device)
			r := request(s, "POST", "/api/device-action", body(tc.action, tc.confirmed), browserHeaders(csrf), cookie)
			if r.Code != tc.code {
				t.Fatalf("%d: %s", r.Code, r.Body.String())
			}
			if len(b.submitted) != 0 {
				t.Fatal("rejected action reached dispatch")
			}
		})
	}
	b.device = initial
	for _, until := range []int64{time.Now().Unix() - 10, time.Now().Unix() + 120} {
		var payload map[string]any
		json.Unmarshal([]byte(body("shutdown", true)), &payload)
		payload["valid_until"] = until
		encoded, _ := json.Marshal(payload)
		if response := request(s, "POST", "/api/device-action", string(encoded), browserHeaders(csrf), cookie); response.Code != 400 {
			t.Fatal("unsafe execution window admitted", response.Body.String())
		}
		if len(b.submitted) != 0 {
			t.Fatal("expired power plan reached broker")
		}
	}
	if r := request(s, "POST", "/api/device-action", body("shutdown", true), browserHeaders("wrong"), cookie); r.Code != 403 {
		t.Fatal("CSRF bypass")
	}
	if r := request(s, "POST", "/api/device-action", body("shutdown", true), browserHeaders(csrf), cookie); r.Code != 202 {
		t.Fatal(r.Body.String())
	}
	r := b.submitted[0]
	if r.QueueIfOffline || r.QueueTTLMS != 0 || !strings.Contains(r.Args[4], "/s /t 0") || !strings.Contains(r.Args[4], "POWER_REQUEST_EXPIRED") || strings.Contains(r.Args[4], " /f") || r.RequestID != "power-request" || r.Profile != initial.Profile {
		t.Fatalf("unsafe power plan: %+v", r)
	}
	// Simulate a lost broker acknowledgement, not a failed power transition.
	b.submitError = errors.New("connection closed")
	response := request(s, "POST", "/api/device-action", body("restart", true), browserHeaders(csrf), cookie)
	if response.Code != 502 || !strings.Contains(response.Body.String(), `"outcome_uncertain":true`) || !strings.Contains(response.Body.String(), "power-request") {
		t.Fatal("uncertainty lost", response.Body.String())
	}
}

func TestDeviceRouteActionMatrixAndNoDispatchOnOpen(t *testing.T) {
	for _, tc := range []struct {
		os, route, uid string
		power, screen  bool
	}{
		{"windows", "native", "S-1-5-18", true, false}, {"windows", "native", "S-1-5-21-user", false, false},
		{"linux", "native", "0", true, false}, {"linux", "native", "1000", false, false},
		{"android", "termux", "10217", false, false}, {"android", "adb", "2000", false, true},
	} {
		d := adminDevice()
		d.Identity.OS = tc.os
		d.Identity.UID = tc.uid
		d.Route = tc.route
		for _, a := range deviceActions(d) {
			if (a.ID == "shutdown" && a.Enabled != tc.power) || (a.ID == "wake-screen" && a.Enabled != tc.screen) {
				t.Fatalf("unexpected support for %v: %v", tc, a)
			}
		}
		b := &deviceBroker{device: d}
		s, _ := New(b, "127.0.0.1:9460")
		cookie, _, _ := connect(t, s)
		v := request(s, "GET", "/api/device-detail?device_id=fixture&route="+tc.route+"&profile=machine-admin", "", nil, cookie)
		if v.Code != 200 || len(b.submitted) != 0 {
			t.Fatal("opening details submitted a command", v.Body.String())
		}
	}
	linux := adminDevice()
	linux.Identity.OS = "linux"
	linux.Identity.UID = "0"
	r := deviceActionRequest(linux, "shutdown", "id", time.Now().Unix()+25)
	if !strings.Contains(r.Args[1], "/run/systemd/system") || !strings.Contains(r.Args[1], "--no-ask-password poweroff") || strings.Contains(r.Args[1], "sudo") {
		t.Fatal("power plan lost its platform or no-elevation guard")
	}
}

func TestWakeSettingsBindingAndPrivateNetworkBoundary(t *testing.T) {
	d := adminDevice()
	d.Online = false
	c := newDeviceControls()
	root := filepath.Join(tempRoot(t), "dashboard")
	if err := writeLauncherKey(root, "9460", "test-key"); err != nil {
		t.Fatal(err)
	}
	if err := c.open(root); err != nil {
		t.Fatal(err)
	}
	n := wakeNetwork{"192.168.50.4/24", "Private fixture", net.ParseIP("192.168.50.4"), net.ParseIP("192.168.50.255")}
	c.networks = func() []wakeNetwork { return []wakeNetwork{n} }
	if err := c.configure(d, "01:11:22:33:44:55", n.ID); err == nil {
		t.Fatal("multicast MAC accepted")
	}
	if err := c.configure(d, "02:11:22:33:44:55", "8.8.8.8/24"); err == nil {
		t.Fatal("arbitrary destination accepted")
	}
	if err := c.configure(d, "02:11:22:33:44:55", n.ID); err != nil {
		t.Fatal(err)
	}
	reloaded := newDeviceControls()
	if err := reloaded.open(root); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.settings, reloaded.settings) {
		t.Fatal("wake settings did not persist")
	}
	sends := 0
	c.send = func(actual wakeNetwork, mac net.HardwareAddr) error {
		if actual.ID != n.ID || mac.String() != "02:11:22:33:44:55" {
			t.Fatal("wrong wake destination")
		}
		sends++
		return nil
	}
	first, err := c.wake(d, "one")
	if err != nil {
		t.Fatal(err)
	}
	again, err := c.wake(d, "one")
	if err != nil || again != first || sends != 1 {
		t.Fatal("same request sent again")
	}
	if _, err := c.wake(d, "two"); err == nil {
		t.Fatal("immediate repeated wake allowed")
	}
	d.Identity.UID = "different"
	if _, err := c.wake(d, "three"); err == nil {
		t.Fatal("wake settings reused after account change")
	}
	d = adminDevice()
	d.Revoked = true
	if _, err := c.wake(d, "one"); err == nil {
		t.Fatal("revoked route recovered a wake")
	}
	for _, network := range privateWakeNetworks() {
		if !network.Source.IsPrivate() || !network.Broadcast.IsPrivate() {
			t.Fatal("public wake interface offered")
		}
	}
}

func TestWakePacketObservedOnLocalUDPReceiver(t *testing.T) {
	receiver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	mac, _ := net.ParseMAC("02:11:22:33:44:55")
	n := wakeNetwork{Source: net.IPv4(127, 0, 0, 1), Broadcast: net.IPv4(127, 0, 0, 1)}
	if err := sendMagicPacket(n, mac, receiver.LocalAddr().(*net.UDPAddr).Port); err != nil {
		t.Fatal(err)
	}
	receiver.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 256)
	count, _, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	if count != 102 {
		t.Fatalf("received %d bytes", count)
	}
	for i := 0; i < 6; i++ {
		if buf[i] != 255 {
			t.Fatal("missing synchronization header")
		}
	}
	for i := 6; i < count; i++ {
		if buf[i] != mac[(i-6)%6] {
			t.Fatal("incorrect Ethernet address repetition")
		}
	}
}
