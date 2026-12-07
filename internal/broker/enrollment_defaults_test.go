package broker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestTermuxEnrollmentDefaultsPersistThroughEnrollment(t *testing.T) {
	h := fixture(t)
	for _, explicitNull := range []bool{false, true} {
		spec := map[string]any{"name": "Termux fixture", "route": "termux", "profile": "termux-app"}
		if explicitNull {
			spec["capabilities"] = nil // The CLI encodes an omitted slice as null.
		}
		w := apiRequest(t, h, "/v1/enrollments", spec, true)
		if w.Code != 201 {
			t.Fatalf("default enrollment HTTP %d", w.Code)
		}
		var ticket struct{ Token string }
		if err := json.Unmarshal(w.Body.Bytes(), &ticket); err != nil {
			t.Fatal(err)
		}
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
		if err != nil {
			t.Fatal(err)
		}
		enrollment := protocol.Enrollment{Token: ticket.Token, CSR: csr}
		reply, err := h.Enroll(context.Background(), enrollment)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"exec", "files.read", "files.write", "files.list", "files.stat", "transfer"}
		stored, err := h.loadDevice(reply.Device.ID, "termux")
		if err != nil || !reflect.DeepEqual(stored.Capabilities, want) || !reflect.DeepEqual(reply.Device.Capabilities, want) {
			t.Fatal("default grants were not persisted and returned to the endpoint", err)
		}
		retry, err := h.Enroll(context.Background(), enrollment)
		if err != nil || retry.Device.ID != reply.Device.ID || !reflect.DeepEqual(retry.Device.Capabilities, want) {
			t.Fatal("enrollment retry did not retain the original identity and grant", err)
		}
	}
}

func TestTermuxEnrollmentDefaultsPreserveExplicitScope(t *testing.T) {
	h := fixture(t)
	existing := protocol.Device{ID: "existing-phone", Route: "termux", Profile: "termux-app", Capabilities: []string{"files.read"}}
	if err := h.saveDevice(existing); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		changes map[string]any
		status  int
		want    []string
	}{
		{"empty list", map[string]any{"capabilities": []string{}}, 400, nil},
		{"read only", map[string]any{"capabilities": []string{"files.read"}}, 201, []string{"files.read"}},
		{"exec only", map[string]any{"capabilities": []string{"exec"}}, 201, []string{"exec"}},
		{"native", map[string]any{"route": "native"}, 400, nil},
		{"adb", map[string]any{"route": "adb", "profile": "adb-shell"}, 400, nil},
		{"custom profile", map[string]any{"profile": "termux-read-only"}, 400, nil},
		{"missing name", map[string]any{"name": ""}, 400, nil},
		{"re-enrollment", map[string]any{"device_id": existing.ID}, 400, nil},
		{"explicit re-enrollment", map[string]any{"device_id": existing.ID, "capabilities": []string{"files.read"}}, 201, []string{"files.read"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := map[string]any{"name": "Termux fixture", "route": "termux", "profile": "termux-app"}
			for key, value := range test.changes {
				spec[key] = value
			}
			w := apiRequest(t, h, "/v1/enrollments", spec, true)
			if w.Code != test.status {
				t.Fatalf("enrollment HTTP %d, want %d", w.Code, test.status)
			}
			if w.Code == 201 {
				var reply struct{ Token string }
				if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
					t.Fatal(err)
				}
				var data []byte
				if err := h.db.QueryRow("SELECT data FROM tickets WHERE k=?", protocol.Digest(reply.Token)).Scan(&data); err != nil {
					t.Fatal(err)
				}
				var ticket Ticket
				if err := json.Unmarshal(data, &ticket); err != nil || !reflect.DeepEqual(ticket.Spec.Capabilities, test.want) {
					t.Fatal("explicit capabilities changed", err)
				}
			}
		})
	}
	stored, err := h.loadDevice(existing.ID, existing.Route)
	if err != nil || !reflect.DeepEqual(stored.Capabilities, existing.Capabilities) {
		t.Fatal("creating a ticket changed an existing grant", err)
	}
	spec := map[string]any{"name": "Termux fixture", "route": "termux", "profile": "termux-app"}
	if w := apiRequest(t, h, "/v1/enrollments", spec, false); w.Code != 401 {
		t.Fatalf("default enrollment bypassed operator authentication: HTTP %d", w.Code)
	}
}
