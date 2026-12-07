package autoupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsInstallationServiceNameIsRestricted(t *testing.T) {
	endpoint := &InstallationConfig{}
	controller := &InstallationConfig{ControllerInbox: `C:\controller`}
	for _, tc := range []struct {
		name     string
		platform string
		config   Config
		want     bool
	}{
		{"default endpoint", "windows", Config{}, true},
		{"default linux", "linux", Config{}, true},
		{"independent endpoint", "windows", Config{WindowsServiceName: "TendrilAgentInstallation", Installation: endpoint}, true},
		{"wrong platform", "linux", Config{WindowsServiceName: "TendrilAgentInstallation", Installation: endpoint}, false},
		{"no manager", "windows", Config{WindowsServiceName: "TendrilAgentInstallation"}, false},
		{"controller", "windows", Config{WindowsServiceName: "TendrilAgentInstallation", Installation: controller}, false},
		{"arbitrary service", "windows", Config{WindowsServiceName: "OtherService", Installation: endpoint}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validWindowsServiceName(tc.config, tc.platform); got != tc.want {
				t.Fatalf("validWindowsServiceName() = %v, want %v", got, tc.want)
			}
		})
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"windows_service_name":"OtherService","installation":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "invalid Windows installation manager service name") {
		t.Fatalf("Load accepted an arbitrary service name: %v", err)
	}
}
