package presenceinfo

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDeadEndpointDoesNotStayConnected(t *testing.T) {
	p := filepath.Join(t.TempDir(), "presence.json")
	s := Status{Role: "Endpoint", State: "Connected", Updated: time.Now().Add(-time.Minute)}
	b, _ := json.Marshal(s)
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	if got := Read(p); got.State != "Not reporting" {
		t.Fatal(got)
	}
	s.Updated = time.Now()
	b, _ = json.Marshal(s)
	_ = os.WriteFile(p, b, 0600)
	if got := Read(p); got.State != "Connected" {
		t.Fatal(got)
	}
}
