//go:build windows

package broker

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/endpoint"
	"github.com/thortain/tendril-public/internal/management"
)

// Opt-in installed-package drill, with real stdio MCP and private TLS. It uses
// disposable directories and deliberately skips shortcuts/HKCU app registration.
func TestManagementPackagedBootstrap(t *testing.T) {
	pack := os.Getenv("TENDRIL_MANAGEMENT_PACKAGE")
	if pack == "" {
		t.Skip("build desktop package and set TENDRIL_MANAGEMENT_PACKAGE for installed-package acceptance")
	}
	f := setupManagementFixture(t)
	f.grant(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	endCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- endpoint.Run(endCtx, f.config) }()
	defer func() {
		stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("endpoint did not stop")
		}
	}()
	root := tempRoot(t)
	state := filepath.Join(root, "operator")
	install := filepath.Join(root, "programs")
	settings := filepath.Join(root, "settings")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := "& " + quote(filepath.Join(pack, "Setup-Management.ps1")) + " -Harness Bundle -EndpointConfig " + quote(f.config) + " -StateDirectory " + quote(state) + " -InstallRoot " + quote(install) + " -SettingsDirectory " + quote(settings) + " -NoShortcuts -NoRegistration | ConvertTo-Json -Depth 4"
	var first management.Identity
	for i := 0; i < 2; i++ {
		cmd := exec.CommandContext(ctx, "pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
		out, err := cmd.Output()
		if err != nil {
			if e, ok := err.(*exec.ExitError); ok {
				t.Fatalf("package setup failed: %s", e.Stderr)
			}
			t.Fatal(err)
		}
		var result struct {
			ManagementInstalled, McpVerified, LocalEndpointOnline, HarnessReconnectRequired, RebootRequired bool
			Console, ClientConfig                                                                           string
		}
		if err = json.Unmarshal(out, &result); err != nil {
			t.Fatalf("invalid setup receipt: %v", err)
		}
		if !result.ManagementInstalled || !result.McpVerified || !result.LocalEndpointOnline || result.RebootRequired {
			t.Fatalf("incomplete setup receipt: %+v", result)
		}
		if _, err = os.Stat(result.Console); err != nil {
			t.Fatal("installed console absent", err)
		}
		c := management.Connection{Broker: f.endpoint.Broker, ServerName: f.endpoint.ServerName, StateDir: state}
		id, err := management.Load(c)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = id
		} else if first.ID != id.ID || string(first.Key) != string(id.Key) {
			t.Fatal("repeat package setup changed identity")
		}
	}
}
