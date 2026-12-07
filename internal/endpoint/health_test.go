package endpoint

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestHealthRejectsNonLoopbackAndServesObservedRegistration(t *testing.T) {
	r := &runner{config: protocol.Config{DeviceID: "dev-h", Name: "fixture", Route: "native", Profile: "operator", Broker: "127.0.0.1:19777"}, sessions: map[string]*ptySession{}}
	if _, err := newHealthServer("10.0.0.5:9446", r); err == nil {
		t.Fatal("accepted non-loopback listener")
	}
	if _, err := newHealthServer("9446", r); err == nil {
		t.Fatal("accepted address without host")
	}
	srv, err := newHealthServer("127.0.0.1:0", r)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.shutdown()
	client := &http.Client{Timeout: time.Second}
	get := func(path string) []byte {
		t.Helper()
		response, err := client.Get("http://" + srv.address + path)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != 200 {
			t.Fatalf("health response: %d %v", response.StatusCode, err)
		}
		return body
	}
	before := get("/health")
	if strings.Contains(string(before), "last_registered") {
		t.Fatal("never-registered endpoint advertised a registration time")
	}
	registered := time.Now().UTC()
	r.mu.Lock()
	r.lastRegistered = registered
	r.mu.Unlock()
	r.presenceConnected.Store(true)
	var h Health
	if err := json.Unmarshal(get("/health"), &h); err != nil {
		t.Fatal(err)
	}
	if h.DeviceID != "dev-h" || !h.Connected || h.LastRegistered == nil || !h.LastRegistered.Equal(registered) {
		t.Fatalf("registration snapshot wrong: %+v", h)
	}
	r.presenceConnected.Store(false)
	if body := string(get("/")); !strings.Contains(body, "disconnected (last registered "+registered.Format(time.RFC3339)+")") {
		t.Fatalf("disconnect page did not retain observed registration: %s", body)
	}
}
