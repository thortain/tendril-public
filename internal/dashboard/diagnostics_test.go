package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type privateDiagnosticBroker struct{}

func (privateDiagnosticBroker) Call(_ context.Context, _ string, path string, _ any, out any) error {
	switch v := out.(type) {
	case *protocol.JobList:
		v.Jobs = []protocol.JobSummary{{ID: strings.Repeat("a", 32), RequestID: "secret-canary", Path: "secret-canary", Executable: "secret-canary", Operation: "files.read", State: "failed", Error: "Access is denied: secret-canary"}}
	case *[]protocol.Device:
		*v = []protocol.Device{{ID: "secret-canary", Name: "secret-canary", Route: "native", Profile: "secret-canary", Version: "secret-canary", Identity: protocol.Identity{Account: "secret-canary", Hostname: "secret-canary", OS: "windows"}}}
	default:
		return errors.New("broker 404: secret-canary")
	}
	return nil
}

func TestDiagnosticsPrivateReportAndBrowserBoundary(t *testing.T) {
	s, _ := New(privateDiagnosticBroker{}, "127.0.0.1:9460")
	if got := request(s, "GET", "/api/diagnostics/export", "", nil, nil); got.Code != 401 {
		t.Fatalf("anonymous export: %d", got.Code)
	}
	cookie, csrf, _ := connect(t, s)
	if got := request(s, "POST", "/api/diagnostics", `{"enabled":true}`, browserHeaders("wrong"), cookie); got.Code != 403 {
		t.Fatal("mode changed without CSRF")
	}
	if got := request(s, "POST", "/api/diagnostics", `{"enabled":true}`, browserHeaders(csrf), cookie); got.Code != 200 {
		t.Fatal(got.Body.String())
	}
	if got := request(s, "POST", "/api/diagnostics/browser", `{"code":"SCRIPT_ERROR","view":"files","message":"secret-canary"}`, browserHeaders(csrf), cookie); got.Code != 400 {
		t.Fatal("arbitrary browser message accepted")
	}
	if got := request(s, "POST", "/api/diagnostics/browser", `{"code":"SCRIPT_ERROR","view":"files"}`, browserHeaders(csrf), cookie); got.Code != 202 {
		t.Fatal(got.Body.String())
	}
	request(s, "GET", "/api/sessions?secret-canary", "", nil, cookie)
	export := request(s, "GET", "/api/diagnostics/export", "", nil, cookie)
	if export.Code != 200 || strings.Contains(export.Body.String(), "secret-canary") {
		t.Fatalf("unsafe export: %s", export.Body.String())
	}
	if !strings.Contains(export.Body.String(), "ACCESS_DENIED") || !strings.Contains(export.Body.String(), "SCRIPT_ERROR") {
		t.Fatal("useful diagnostic categories missing")
	}
	s.diagnostics.mu.Lock()
	s.diagnostics.until = time.Now().Add(-time.Second)
	s.diagnostics.mu.Unlock()
	before := len(s.diagnostics.events)
	request(s, "POST", "/api/diagnostics/browser", `{"code":"NETWORK_ERROR","view":"jobs"}`, browserHeaders(csrf), cookie)
	if len(s.diagnostics.events) != before {
		t.Fatal("verbose capture continued after expiry")
	}
	foreign := browserHeaders(csrf)
	foreign["Origin"] = "http://evil.invalid"
	if got := request(s, "GET", "/api/diagnostics/export", "", foreign, cookie); got.Code != http.StatusForbidden {
		t.Fatal("cross-origin export accepted")
	}
}

func TestDiagnosticsPersistsBoundsAndExpiresOnRestart(t *testing.T) {
	dir := tempRoot(t)
	if err := writeLauncherKey(dir, "9460", "test"); err != nil {
		t.Fatal(err)
	}
	d := newDiagnostics()
	d.open(dir)
	d.until = time.Now().Add(time.Minute)
	d.record(diagnosticEvent{Kind: "browser", Code: "SCRIPT_ERROR", Resource: "files"}, true)
	d.mu.Lock()
	d.size = diagnosticLimit
	d.mu.Unlock()
	d.record(diagnosticEvent{Kind: "mode", Code: "DEVELOPMENT_ENABLED"}, false)
	d.close()
	for _, name := range []string{"diagnostics.jsonl", "diagnostics.previous.jsonl"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Size() > diagnosticLimit {
			t.Fatalf("rotation failed: %v", err)
		}
	}
	restarted := newDiagnostics()
	restarted.open(dir)
	defer restarted.close()
	data, _ := json.Marshal(restarted.snapshot())
	if !strings.Contains(string(data), "SCRIPT_ERROR") || restarted.snapshot()["development"] != false || restarted.snapshot()["persistent"] != true {
		t.Fatalf("restart lost evidence or retained debug mode: %s", data)
	}
	for i := 0; i < 5000; i++ {
		restarted.record(diagnosticEvent{Kind: "browser", Code: "SCRIPT_ERROR"}, false)
	}
	if len(restarted.events) > diagnosticEvents || restarted.dropped == 0 {
		t.Fatal("event flood was not bounded")
	}
}
