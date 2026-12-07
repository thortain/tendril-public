package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type deviceTarget struct {
	DeviceID string `json:"device_id"`
	Route    string `json:"route"`
	Profile  string `json:"profile"`
	Identity string `json:"identity_key"`
}

type deviceAction struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason"`
}

// Bind a form to the reported execution identity and credential, not a volatile
// heartbeat/PID. A reconnect under a different identity requires a fresh form.
func deviceIdentity(d protocol.Device) string {
	b, _ := json.Marshal([]string{d.ID, d.Route, d.Profile, d.Identity.OS, d.Identity.Arch, d.Identity.Account, d.Identity.UID, d.CredentialID, d.PublicKeySHA256})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func deviceActions(d protocol.Device) []deviceAction {
	common := ""
	switch {
	case d.Revoked:
		common = "This route is revoked."
	case !d.Online:
		common = "This route is offline. Power commands are never queued offline."
	case !slices.Contains(d.Capabilities, "exec"):
		common = "This route does not grant command execution."
	}
	knownOS := d.Identity.OS == "windows" || d.Identity.OS == "linux" || d.Identity.OS == "android"
	nativePower := d.Route == "native" && ((d.Identity.OS == "windows" && d.Identity.UID == "S-1-5-18") || (d.Identity.OS == "linux" && d.Identity.UID == "0"))
	adb := d.Identity.OS == "android" && d.Route == "adb" && d.Identity.UID == "2000"
	items := []deviceAction{}
	for _, v := range []struct {
		id, label string
		supported bool
		reason    string
	}{
		{"diagnostics", "Collect live diagnostics", knownOS, "No diagnostic collector for this platform."},
		{"restart", "Restart", nativePower, "Requires a native Windows SYSTEM or Linux root route. Linux also requires running systemd."},
		{"shutdown", "Shut down", nativePower, "Requires a native Windows SYSTEM or Linux root route. Linux also requires running systemd."},
		{"wake-screen", "Wake screen", adb, "Requires the paired Android ADB shell route. This does not power on a stopped device."},
		{"sleep-screen", "Turn screen off", adb, "Requires the paired Android ADB shell route."},
	} {
		reason := common
		if reason == "" && !v.supported {
			reason = v.reason
		}
		items = append(items, deviceAction{v.id, v.label, reason == "", reason})
	}
	return items
}

func (s *Server) findDevice(ctx context.Context, target deviceTarget) (protocol.Device, error) {
	var devices []protocol.Device
	if err := s.broker.Call(ctx, "GET", "/v1/devices", nil, &devices); err != nil {
		return protocol.Device{}, err
	}
	for _, d := range devices {
		if d.ID == target.DeviceID && d.Route == target.Route && d.Profile == target.Profile {
			return d, nil
		}
	}
	return protocol.Device{}, errors.New("The selected device route/profile is no longer available. Refresh the device list.")
}

func (s *Server) deviceAPI(ctx context.Context, w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/api/device-notification" {
		s.deviceNotificationAPI(ctx, w, r)
		return true
	}
	if r.URL.Path == "/api/device-update" {
		s.deviceUpdateAPI(ctx, w, r)
		return true
	}
	if r.URL.Path != "/api/device-detail" && r.URL.Path != "/api/device-action" && r.URL.Path != "/api/device-wake" {
		return false
	}
	if r.Method == "GET" && r.URL.Path == "/api/device-wake" {
		q := r.URL.Query()
		d, err := s.findDevice(ctx, deviceTarget{DeviceID: q.Get("device_id"), Route: q.Get("route"), Profile: q.Get("profile")})
		if err != nil {
			upstreamFailure(w, err, "")
			return true
		}
		if !wakeEligible(d) || deviceIdentity(d) != q.Get("identity_key") {
			failure(w, 409, "Wake receipt identity is no longer available.")
			return true
		}
		s.deviceControls.mu.Lock()
		v, ok := s.deviceControls.receipts[deviceIdentity(d)+":"+q.Get("request_id")]
		s.deviceControls.mu.Unlock()
		if !ok || time.Since(v.SentAt) > 10*time.Minute {
			failure(w, 404, "No retained wake receipt. Delivery is unknown; receipts expire after ten minutes or a dashboard restart.")
			return true
		}
		reply(w, 200, v)
		return true
	}
	if r.Method == "GET" && r.URL.Path == "/api/device-detail" {
		q := r.URL.Query()
		d, err := s.findDevice(ctx, deviceTarget{DeviceID: q.Get("device_id"), Route: q.Get("route"), Profile: q.Get("profile")})
		if err != nil {
			upstreamFailure(w, err, "")
			return true
		}
		var jobs protocol.JobList
		filter := url.Values{"device_id": {d.ID}, "route": {d.Route}, "limit": {"8"}}
		jobsErr := s.broker.Call(ctx, "GET", "/v1/jobs?"+filter.Encode(), nil, &jobs)
		reply(w, 200, map[string]any{"device": d, "identity_key": deviceIdentity(d), "observed_at": time.Now().UTC(), "actions": deviceActions(d), "update_action": deviceUpdateAction(d), "notification_action": deviceNotificationAction(d), "recent_jobs": jobs.Jobs, "jobs_unavailable": jobsErr != nil, "wake": s.deviceControls.describe(d)})
		return true
	}
	if r.Method != "POST" || r.URL.Path == "/api/device-detail" {
		failure(w, 405, "method not allowed")
		return true
	}
	var in struct {
		deviceTarget
		Action     string `json:"action"`
		RequestID  string `json:"request_id"`
		Confirmed  bool   `json:"confirmed"`
		ValidUntil int64  `json:"valid_until"`
		MAC        string `json:"mac"`
		Network    string `json:"network"`
	}
	if err := readJSON(w, r, &in); err != nil {
		failure(w, 400, err.Error())
		return true
	}
	d, err := s.findDevice(ctx, in.deviceTarget)
	if err != nil {
		upstreamFailure(w, err, "")
		return true
	}
	if in.Identity != deviceIdentity(d) {
		failure(w, 409, "The device identity changed. Reopen its details before acting.")
		return true
	}
	if r.URL.Path == "/api/device-wake" {
		if err := s.deviceControls.configure(d, in.MAC, in.Network); err != nil {
			failure(w, 400, err.Error())
			return true
		}
		reply(w, 200, s.deviceControls.describe(d))
		return true
	}
	if !jobID.MatchString(in.RequestID) {
		failure(w, 400, "A stable request ID is required.")
		return true
	}
	if in.Action != "diagnostics" && !in.Confirmed {
		failure(w, 400, "Confirm the action for this exact device and route.")
		return true
	}
	if in.Action == "wake" {
		out, err := s.deviceControls.wake(d, in.RequestID)
		if err != nil {
			failure(w, 400, err.Error())
			return true
		}
		reply(w, 200, out)
		return true
	}
	allowed := false
	for _, action := range deviceActions(d) {
		if action.ID == in.Action {
			if !action.Enabled {
				failure(w, 409, action.Reason)
				return true
			}
			allowed = true
		}
	}
	if !allowed {
		failure(w, 400, "Unsupported device action.")
		return true
	}
	if in.Action != "diagnostics" {
		now := time.Now().Unix()
		if in.ValidUntil < now || in.ValidUntil > now+30 {
			failure(w, 400, "Power action expired or has an invalid execution window. Reopen confirmation.")
			return true
		}
	}
	req := deviceActionRequest(d, in.Action, in.RequestID, in.ValidUntil)
	if err := req.Validate(); err != nil {
		failure(w, 400, err.Error())
		return true
	}
	var job protocol.Job
	if err := s.broker.Call(ctx, "POST", "/v1/jobs", req, &job); err != nil {
		upstreamFailure(w, err, in.RequestID)
		return true
	}
	reply(w, 202, job)
	return true
}

func deviceActionRequest(d protocol.Device, action, id string, validUntil int64) protocol.Request {
	r := protocol.Request{Version: protocol.Version, RequestID: id, DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", TimeoutMS: 30000}
	// Admission rejects offline devices, but an already admitted job can wait
	// behind other work. The endpoint-side clock check refuses delayed power
	// changes even with an older broker's two-minute queue deadline. Clock skew
	// fails closed. Keep the supplied window in the immutable request envelope.
	posixWindow := fmt.Sprintf(`now=$(date +%%s) || exit 1; [ "$now" -ge %d ] && [ "$now" -le %d ] || { echo 'POWER_REQUEST_EXPIRED: collect fresh status and confirm again.' >&2; exit 1; }; `, validUntil-30, validUntil)
	switch {
	case action == "diagnostics" && d.Identity.OS == "windows":
		r.Executable = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
		r.Args = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", windowsDiagnostics}
	case action == "diagnostics":
		r.Executable = "/bin/sh"
		if d.Identity.OS == "android" {
			r.Executable = "/system/bin/sh"
		}
		r.Args = []string{"-c", posixDiagnostics}
	case action == "wake-screen" || action == "sleep-screen":
		r.Executable = "/system/bin/sh"
		key := "KEYCODE_WAKEUP"
		if action == "sleep-screen" {
			key = "KEYCODE_SLEEP"
		}
		r.Args = []string{"-c", posixWindow + `[ "$(id -u)" = 2000 ] || exit 1; exec /system/bin/input keyevent ` + key}
	case d.Identity.OS == "windows":
		r.Executable = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
		mode := "/s"
		if action == "restart" {
			mode = "/r"
		}
		// A nonzero Windows timeout implies /f. Keep zero and never force-close apps.
		r.Args = []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command", fmt.Sprintf(`$ErrorActionPreference='Stop'; $now=[DateTimeOffset]::UtcNow.ToUnixTimeSeconds(); if ($now -lt %d -or $now -gt %d) { throw 'POWER_REQUEST_EXPIRED: collect fresh status and confirm again.' }; if ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value -ne 'S-1-5-18') { throw 'Windows SYSTEM execution is required.' }; & "$env:SystemRoot\System32\shutdown.exe" %s /t 0; exit $LASTEXITCODE`, validUntil-30, validUntil, mode)}
	case d.Identity.OS == "linux":
		r.Executable = "/bin/sh"
		mode := "poweroff"
		if action == "restart" {
			mode = "reboot"
		}
		r.Args = []string{"-c", posixWindow + `test "$(id -u)" = 0 && test -d /run/systemd/system && command -v systemctl >/dev/null || { echo 'Native root and running systemd are required.' >&2; exit 1; }; exec systemctl --no-ask-password ` + mode}
	}
	return r
}

// Fixed, read-only collectors. Output is private retained job data; it is not
// copied into the sanitized companion diagnostic export. Missing facilities are
// reported per section instead of implying that absence means healthy.
const windowsDiagnostics = `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
function Section($name, [scriptblock]$read) {
  Write-Output ('TENDRIL_SECTION '+$name)
  try { & $read | Out-String -Width 160 | Write-Output } catch { Write-Output ('Unavailable: '+$_.Exception.Message) }
}
Section 'System and uptime' { Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,OSArchitecture,LastBootUpTime,@{n='Uptime';e={(Get-Date)-$_.LastBootUpTime}} | Format-List }
Section 'CPU and memory' {
  Get-CimInstance Win32_Processor | Select-Object Name,NumberOfCores,NumberOfLogicalProcessors,LoadPercentage | Format-List
  Get-CimInstance Win32_OperatingSystem | Select-Object @{n='TotalMemoryMiB';e={[math]::Round($_.TotalVisibleMemorySize/1024)}},@{n='FreeMemoryMiB';e={[math]::Round($_.FreePhysicalMemory/1024)}} | Format-List
}
Section 'Storage' { Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' | Select-Object DeviceID,FileSystem,@{n='SizeGiB';e={[math]::Round($_.Size/1GB,1)}},@{n='FreeGiB';e={[math]::Round($_.FreeSpace/1GB,1)}} | Format-Table -AutoSize }
Section 'Network' { Get-CimInstance Win32_NetworkAdapterConfiguration -Filter 'IPEnabled=True' | Select-Object Description,MACAddress,IPAddress,IPSubnet,DefaultIPGateway | Format-List }
Section 'Execution account' { whoami.exe /user }
`

const posixDiagnostics = `section() { printf '\nTENDRIL_SECTION %s\n' "$1"; }
section 'System and uptime'
uname -srmo 2>&1
if [ -r /etc/os-release ]; then sed -n '/^PRETTY_NAME=/p' /etc/os-release; fi
if command -v getprop >/dev/null 2>&1; then printf 'Android release: '; getprop ro.build.version.release; printf 'Model: '; getprop ro.product.model; fi
if [ -r /proc/uptime ]; then printf 'Uptime seconds: '; cat /proc/uptime; else uptime 2>&1; fi
section 'CPU and memory'
if command -v getconf >/dev/null 2>&1; then printf 'Logical CPUs: '; getconf _NPROCESSORS_ONLN 2>&1; elif [ -r /sys/devices/system/cpu/online ]; then printf 'Online CPU IDs: '; cat /sys/devices/system/cpu/online; else echo 'CPU count unavailable to this account.'; fi
if [ -r /proc/loadavg ]; then printf 'Load averages: '; cat /proc/loadavg 2>&1; else echo 'Load averages unavailable to this account.'; fi
if [ -r /proc/meminfo ]; then sed -n '/^MemTotal:/p;/^MemAvailable:/p;/^MemFree:/p;/^SwapTotal:/p;/^SwapFree:/p' /proc/meminfo; else echo 'Memory counters unavailable to this account.'; fi
section 'Storage'
df -h / "${HOME:-/}" 2>&1
section 'Network'
if command -v ip >/dev/null 2>&1; then ip -o address show 2>&1; ip route show 2>&1; elif [ -x /system/bin/ip ]; then /system/bin/ip -o address show 2>&1; /system/bin/ip route show 2>&1; else echo 'Network inspection unavailable: ip tool missing.'; fi
section 'Execution account'
id 2>&1
section 'Power support'
if [ -d /run/systemd/system ] && command -v systemctl >/dev/null 2>&1; then echo 'Running systemd detected; native root power requests supported.'; else echo 'Native systemd power requests unavailable.'; fi
`
