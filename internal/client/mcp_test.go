package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/thortain/tendril-public/internal/protocol"
)

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func TestMCPHTTPContractAndRecovery(t *testing.T) {
	// The submission is accepted but its subsequent status poll fails. The MCP
	// response must retain IDs even though the SDK normally discards error output.
	var notifications []protocol.Request
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/devices":
			io.WriteString(w, "null")
		case r.URL.Path == "/v1/transfers":
			io.WriteString(w, `{"transfers":[]}`)
		case r.Method == "POST" && r.URL.Path == "/v1/jobs":
			var req protocol.Request
			json.NewDecoder(r.Body).Decode(&req)
			if req.Operation == "notification.send" {
				notifications = append(notifications, req)
			}
			json.NewEncoder(w).Encode(protocol.Job{ID: "durable-id", State: "running", Request: req})
		default:
			http.Error(w, "temporary outage", http.StatusServiceUnavailable)
		}
	}))
	defer broker.Close()
	c := &Client{URL: broker.URL, HTTP: broker.Client()}
	h := httptest.NewUnstartedServer(nil)
	token := strings.Repeat("x", 40)
	h.Config.Handler = c.mcpHTTPHandler(h.Listener.Addr().String(), token)
	h.Start()
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, version := range []string{"2026-07-28", "2025-11-25"} {
		t.Run(version, func(t *testing.T) {
			hc := h.Client()
			hc.Transport = bearerTransport{base: http.DefaultTransport, token: token}
			s, err := mcp.NewClient(&mcp.Implementation{Name: "contract-probe", Version: "1"}, nil).Connect(ctx,
				&mcp.StreamableClientTransport{Endpoint: h.URL + "/mcp", HTTPClient: hc}, &mcp.ClientSessionOptions{ProtocolVersion: version})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			catalog, err := s.ListTools(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, tool := range catalog.Tools {
				if tool.Annotations == nil || tool.InputSchema == nil {
					t.Fatalf("missing contract for %s", tool.Name)
				}
				if (tool.Name == "exec" || tool.Name == "transfer_download" || tool.Name == "notify") && tool.Annotations.ReadOnlyHint {
					t.Fatalf("unsafe read-only hint for %s", tool.Name)
				}
			}
			call := func(name string, args any) *mcp.CallToolResult {
				t.Helper()
				r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			d := call("devices", Empty{})
			b, _ := json.Marshal(d.StructuredContent)
			if d.IsError || string(b) != `{"devices":[]}` {
				t.Fatalf("empty inventory: %s", b)
			}
			if call("transfer_status", Empty{}).IsError {
				t.Fatal("omitted transfer ID should list transfers")
			}
			r := call("exec", ExecInput{DeviceID: "fixture", Route: "native", Profile: "operator", RequestID: "once", Executable: "fixture"})
			b, _ = json.Marshal(r.StructuredContent)
			var v JobView
			if err := json.Unmarshal(b, &v); err != nil {
				t.Fatal(err)
			}
			if !r.IsError || v.JobID != "durable-id" || v.RequestID != "once" || v.State != "running" || v.Error == "" {
				t.Fatalf("lost recovery contract: %s", b)
			}
			if len(r.Content) != 1 || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, `"job_id":"durable-id"`) {
				t.Fatal("text-only client lost recovery handle")
			}
			if !call("exec", Empty{}).IsError {
				t.Fatal("missing target accepted")
			}
			n := NotifyInput{DeviceID: "fixture", Route: "native", Profile: "operator", RequestID: "notify-once", Session: strings.Repeat("a", 32), Title: "Notice <&>", Message: "Plain text\nNo action."}
			nr := call("notify", n)
			nb, _ := json.Marshal(nr.StructuredContent)
			if !nr.IsError || !strings.Contains(string(nb), `"job_id":"durable-id"`) || !strings.Contains(string(nb), `"request_id":"notify-once"`) || !strings.Contains(nr.Content[0].(*mcp.TextContent).Text, `"job_id":"durable-id"`) {
				t.Fatalf("notification recovery lost: %s", nb)
			}
			got := notifications[len(notifications)-1]
			if got.NotificationMessage != n.Message || got.NotificationTitle != n.Title || got.NotificationSession != n.Session || got.QueueIfOffline || got.DeviceID != n.DeviceID {
				t.Fatal("notification fields changed")
			}
			before := len(notifications)
			n.RequestID = ""
			bad := call("notify", n)
			if !bad.IsError || len(notifications) != before {
				t.Fatal("invalid notification dispatched")
			}
		})
	}
}

func TestMCPHTTPBoundary(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:9470", "[::]:9470", "localhost:9470", "192.0.2.1:9470", "127.0.0.1:http", "127.0.0.1:-1"} {
		if ValidateMCPListen(addr) == nil {
			t.Fatalf("accepted nonliteral loopback listener %q", addr)
		}
	}
	c := &Client{}
	h := c.mcpHTTPHandler("127.0.0.1:9470", strings.Repeat("x", 40))
	for _, tc := range []struct {
		name, host, origin, token, path string
		status                          int
	}{
		{"unauthenticated", "127.0.0.1:9470", "", "", "/mcp", 401},
		{"wrong token", "127.0.0.1:9470", "", "wrong", "/mcp", 401},
		{"foreign origin", "127.0.0.1:9470", "https://example.invalid", strings.Repeat("x", 40), "/mcp", 403},
		{"null origin", "127.0.0.1:9470", "null", strings.Repeat("x", 40), "/mcp", 403},
		{"wrong host", "example.invalid:9470", "", strings.Repeat("x", 40), "/mcp", 403},
		{"query credential", "127.0.0.1:9470", "", strings.Repeat("x", 40), "/mcp?token=not-supported", 404},
		{"legacy stream", "127.0.0.1:9470", "http://127.0.0.1:9470", strings.Repeat("x", 40), "/mcp", 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://"+tc.host+tc.path, nil)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d, want %d", w.Code, tc.status)
			}
			if w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("unexpected CORS exposure")
			}
		})
	}
	f := filepath.Join(t.TempDir(), "token")
	operator := strings.Repeat("o", 40)
	for _, token := range []string{"short", operator, strings.Repeat("a", 32) + "\ninside"} {
		os.WriteFile(f, []byte(token), 0600)
		if _, err := loadMCPToken(f, operator); err == nil {
			t.Fatal("unsafe token accepted")
		}
	}
}

func TestIntegrationBundleKeepsCredentialsOutAndSettingsIntact(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "server space.exe")
	cfg := filepath.Join(dir, "config space.json")
	os.WriteFile(exe, []byte("not executed"), 0600)
	secret := "never-read-or-export-this-credential"
	os.WriteFile(cfg, []byte(secret), 0600)
	out := filepath.Join(dir, "bundle")
	if err := ExportMCPIntegration(out, exe, cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"connection.json", "mcp-servers.json", "openclaw.json", "vscode-mcp.json", "codex.toml", "handover.md"} {
		b, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Fatal("exported config contents")
		}
		if strings.HasSuffix(name, ".json") && !json.Valid(b) {
			t.Fatalf("invalid JSON in %s", name)
		}
		if name == "handover.md" && (!strings.Contains(string(b), "server space.exe") || !strings.Contains(string(b), "config space.json")) {
			t.Fatal("handover lacks its standalone launch definition")
		}
	}
	if err := ExportMCPIntegration(out, exe, cfg); err == nil {
		t.Fatal("overwrote existing bundle")
	}
	b, _ := os.ReadFile(cfg)
	if string(b) != secret {
		t.Fatal("changed existing configuration")
	}
}
