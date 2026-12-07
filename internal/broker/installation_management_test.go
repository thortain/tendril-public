package broker

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestInstallationGrantAndPrivateReleaseStream(t *testing.T) {
	h, c, j := recoveryFixture(t)
	cc := mtlsStreamsFixture(t, h, c.device.ID, c.device.Route)
	d, err := h.loadDevice(c.device.ID, c.device.Route)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.cfg.StateDir, "releases")
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	object := "artifact-" + strings.Repeat("1", 64) + ".bin"
	payload := bytes.Repeat([]byte("release"), 12000)
	if err = os.WriteFile(filepath.Join(dir, object), payload, 0600); err != nil {
		t.Fatal(err)
	}
	fetch := func(name string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s, e := protocol.Connect(ctx, cc)
		if e != nil {
			return nil, e
		}
		if e = protocol.Send(s, protocol.Message{Kind: "installation-feed", ReleaseFile: name, Device: &d}); e != nil {
			return nil, e
		}
		first, e := protocol.Recv(s)
		if e != nil {
			return nil, e
		}
		if first.Kind != "installation-feed-welcome" || first.BrokerID != h.cfg.BrokerID {
			t.Fatal("unexpected feed identity")
		}
		var result []byte
		for {
			msg, e := protocol.Recv(s)
			if e == io.EOF {
				return result, nil
			}
			if e != nil {
				return nil, e
			}
			if msg.Kind != "installation-bytes" {
				t.Fatal(msg.Kind)
			}
			result = append(result, msg.Data...)
		}
	}
	if _, err = fetch(object); err == nil {
		t.Fatal("unauthorized feed access")
	}
	q := map[string]any{"device_id": d.ID, "route": d.Route, "profile": d.Profile, "enabled": true, "expected_public_key_sha256": strings.Repeat("0", 64)}
	if w := apiRequest(t, h, "/v1/installation-management", q, true); w.Code != 403 {
		t.Fatal("changed key admitted")
	}
	q["expected_public_key_sha256"] = d.PublicKeySHA256
	for range 2 {
		if w := apiRequest(t, h, "/v1/installation-management", q, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	content, err := fetch(object)
	if err != nil || !bytes.Equal(content, payload) {
		t.Fatal("incomplete release", len(content), err)
	}
	for _, name := range []string{"../host.json", "credentials", "artifact-123.bin"} {
		if _, err := fetch(name); err == nil {
			t.Fatal("unexpected release object")
		}
	}
	j.Request.Operation = "agent.update"
	j.State = "outcome_unknown"
	if err = h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	q["enabled"] = false
	if w := apiRequest(t, h, "/v1/installation-management", q, true); w.Code != 409 {
		t.Fatal("uncertain update lost its manager", w.Code)
	}
	j.State = "failed"
	if err = h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	if w := apiRequest(t, h, "/v1/installation-management", q, true); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if _, err = fetch(object); err == nil {
		t.Fatal("revoked feed grant remained usable")
	}
}

func TestControllerDrainFencesNewWorkWhileKeepingInventoryReadable(t *testing.T) {
	h, _, j := recoveryFixture(t)
	id := strings.Repeat("3", 32)
	path := "/v1/controller-maintenance"
	lease := map[string]any{"attempt_id": id}
	if w := apiRequest(t, h, path, lease, false); w.Code != 401 {
		t.Fatal("anonymous maintenance accepted")
	}
	if w := apiRequest(t, h, path, lease, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := apiRequest(t, h, "/v1/jobs", j.Request, true); w.Code != 503 {
		t.Fatal("work admitted while draining", w.Code)
	}
	if w := apiGet(t, h, "/v1/devices", true); w.Code != 200 {
		t.Fatal("inventory blocked")
	}
	if w := apiRequest(t, h, path, map[string]any{"attempt_id": strings.Repeat("4", 32), "release": true}, true); w.Code != 409 {
		t.Fatal("foreign lease release accepted")
	}
	lease["release"] = true
	if w := apiRequest(t, h, path, lease, true); w.Code != 200 {
		t.Fatal("lease release failed")
	}
	j.State = "running"
	if err := h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	delete(lease, "release")
	if w := apiRequest(t, h, path, lease, true); w.Code != 409 {
		t.Fatal("active job allowed controller stop", w.Code)
	}
}
