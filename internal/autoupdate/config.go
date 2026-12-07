// Package autoupdate supervises one endpoint and applies explicitly configured,
// signed releases. The updater is separate from the candidate it may replace.
package autoupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/protocol"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

type Config struct {
	ManualOnly           bool                `json:"manual_only,omitempty"`
	SupervisorControl    bool                `json:"supervisor_control,omitempty"`
	AllowStalledRecovery bool                `json:"allow_stalled_recovery,omitempty"`
	WindowsServiceName   string              `json:"windows_service_name,omitempty"`
	Binary               string              `json:"binary"`
	EndpointConfig       string              `json:"endpoint_config"`
	StateDir             string              `json:"state_dir"`
	Feed                 string              `json:"feed"`
	PublicKey            string              `json:"public_key"`
	CAFile               string              `json:"ca_file,omitempty"`
	IntervalSeconds      int                 `json:"interval_seconds,omitempty"`
	Installation         *InstallationConfig `json:"installation,omitempty"`
	installationManager  bool
	endpoint             protocol.Config
}

// InstallationConfig is provisioned locally. The operator request never
// supplies a component path, executable argument, signing key or feed URL.
type InstallationConfig struct {
	SupervisorBinary string `json:"supervisor_binary"`
	SupervisorConfig string `json:"supervisor_config"`
	HostBinary       string `json:"host_binary,omitempty"`
	HostConfig       string `json:"host_config,omitempty"`
	HostClientConfig string `json:"host_client_config,omitempty"`
	ControllerInbox  string `json:"controller_inbox,omitempty"`
}

func validWindowsServiceName(c Config, platform string) bool {
	return c.WindowsServiceName == "" || (platform == "windows" && c.WindowsServiceName == "TendrilAgentInstallation" && c.Installation != nil && c.Installation.ControllerInbox == "")
}

func (c Config) controlDir() string {
	if c.installationManager {
		return c.StateDir
	}
	return c.endpoint.StateDir
}

func Load(path string) (Config, error) {
	var c Config
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	if len(b) > 16384 {
		return c, errors.New("updater config too large")
	}
	if e = json.Unmarshal(b, &c); e != nil {
		return c, e
	}
	// A controller and an endpoint can coexist on one Windows computer. The
	// controller keeps the historical service name; only an independently
	// managed endpoint may select the second, fixed service name.
	if !validWindowsServiceName(c, runtime.GOOS) {
		return c, errors.New("invalid Windows installation manager service name")
	}
	if c.Installation != nil && c.Installation.ControllerInbox != "" {
		i := c.Installation
		if runtime.GOOS != "windows" || !c.ManualOnly || c.SupervisorControl || c.AllowStalledRecovery || c.EndpointConfig != "" ||
			i.SupervisorConfig != "" || i.SupervisorBinary != "" || c.Feed == "" || !samePath(c.Binary, i.HostBinary) {
			return c, errors.New("local controller updates require an independent manual Windows controller configuration")
		}
		for _, p := range []string{c.StateDir, i.ControllerInbox, c.Binary, c.PublicKey, i.HostConfig, i.HostClientConfig} {
			canon, err := filepath.EvalSymlinks(p)
			if err != nil || !filepath.IsAbs(p) || !samePath(p, canon) {
				return c, errors.New("canonical protected controller inputs required")
			}
		}
		if samePath(c.StateDir, i.ControllerInbox) {
			return c, errors.New("controller inbox must be separate from private recovery state")
		}
		return c, nil
	}
	for _, p := range []string{c.Binary, c.EndpointConfig, c.StateDir, c.PublicKey} {
		if !filepath.IsAbs(p) {
			return c, errors.New("updater paths must be absolute")
		}
	}
	if c.CAFile != "" && !filepath.IsAbs(c.CAFile) {
		return c, errors.New("ca_file must be absolute")
	}
	if c.Feed == "" {
		return c, errors.New("an explicit signed release feed is required")
	}
	if c.IntervalSeconds == 0 {
		c.IntervalSeconds = 900
	}
	if c.IntervalSeconds < 60 || c.IntervalSeconds > 86400 {
		return c, errors.New("update interval must be 60..86400 seconds")
	}
	if c.AllowStalledRecovery && (!c.SupervisorControl || runtime.GOOS != "linux") {
		return c, errors.New("stalled recovery requires the Linux supervisor control channel")
	}
	b, e = os.ReadFile(c.EndpointConfig)
	if e != nil {
		return c, e
	}
	if e = json.Unmarshal(b, &c.endpoint); e != nil {
		return c, e
	}
	if c.SupervisorControl && (c.endpoint.Route == "adb" || !protocol.CapabilityAllowed(c.endpoint.Capabilities, "agent.update")) {
		return c, errors.New("supervisor control requires a native or Termux endpoint with the update grant")
	}
	if c.AllowStalledRecovery && c.endpoint.Route != "native" {
		return c, errors.New("stalled recovery requires the native Linux route")
	}
	if !filepath.IsAbs(c.endpoint.StateDir) || !filepath.IsAbs(c.endpoint.PresenceFile) {
		return c, errors.New("endpoint needs absolute state_dir and presence_file for independent health checks")
	}
	if samePath(c.StateDir, c.endpoint.StateDir) {
		return c, errors.New("use separate updater and endpoint state directories")
	}
	paths := []string{c.Binary, c.EndpointConfig, c.PublicKey}
	if c.CAFile != "" {
		paths = append(paths, c.CAFile)
	}
	for _, p := range paths {
		real, e := filepath.EvalSymlinks(p)
		if e != nil || !samePath(real, p) {
			return c, errors.New("updater input files must use canonical paths")
		}
		st, e := os.Lstat(p)
		if e != nil {
			return c, e
		}
		if !st.Mode().IsRegular() {
			return c, fmt.Errorf("ordinary file required: %s", p)
		}
	}
	if e = os.MkdirAll(c.StateDir, 0700); e != nil {
		return c, e
	}
	real, e := filepath.EvalSymlinks(c.StateDir)
	if e != nil || !samePath(real, c.StateDir) {
		return c, errors.New("updater state must be a canonical directory")
	}
	return c, nil
}
func (c Config) interval() time.Duration { return time.Duration(c.IntervalSeconds) * time.Second }
