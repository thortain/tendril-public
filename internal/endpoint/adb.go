package endpoint

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func validateADBConfig(c protocol.Config) error {
	if !filepath.IsAbs(c.ADBPath) || (c.ADBSerial == "") == (c.ADBWirelessSerial == "") || c.Profile != "adb-shell" || len(c.Capabilities) != 1 || c.Capabilities[0] != "exec" {
		return fmt.Errorf("ADB_CONFIG: absolute adb_path, exactly one of adb_serial or adb_wireless_serial, adb-shell profile and only exec capability required")
	}
	if strings.ContainsAny(c.ADBSerial, "\x00\r\n\t ") {
		return fmt.Errorf("ADB_CONFIG: invalid serial")
	}
	if c.ADBWirelessSerial != "" && !validWirelessSerial(c.ADBWirelessSerial) {
		return fmt.Errorf("ADB_CONFIG: wireless serial must be 1-128 ASCII letters, digits, hyphens or underscores")
	}
	if c.ADBKnownHostsFile != "" && (c.ADBWirelessSerial == "" || !filepath.IsAbs(c.ADBKnownHostsFile)) {
		return fmt.Errorf("ADB_CONFIG: adb_known_hosts_file must be absolute and used only with wireless recovery")
	}
	return nil
}

func adbEnvironment() map[string]string {
	return map[string]string{"ADB_SERVER_SOCKET": "tcp:127.0.0.1:5037", "ANDROID_ADB_SERVER_PORT": "5037"}
}

func adbClient(ctx context.Context, c protocol.Config, args ...string) ([]byte, []byte, error) {
	return adbCommand(ctx, c, append([]string{"-s", c.ADBSerial}, args...)...)
}

func adbCommand(ctx context.Context, c protocol.Config, args ...string) ([]byte, []byte, error) {
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(requestCtx, c.ADBPath, args...)
	silenceChildWindow(cmd)
	cmd.Env = overrideEnv(os.Environ(), adbEnvironment())
	cmd.WaitDelay = time.Second
	output := &capture{}
	cmd.Stdout = captureWriter{output, false}
	cmd.Stderr = captureWriter{output, true}
	err := cmd.Run()
	result := output.result()
	return result.Stdout, result.Stderr, err
}

// Require the existing loopback ADB server. Tendril does not start a separate
// daemon, change its listening interface, enable TCP debugging, or pair devices.
func adbAvailable(ctx context.Context, c protocol.Config) error {
	_, err := adbResolve(ctx, c)
	return err
}

func adbServerAvailable(ctx context.Context) error {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", "127.0.0.1:5037")
	if err != nil {
		return fmt.Errorf("DEVICE_OFFLINE: existing local ADB server unavailable")
	}
	conn.Close()
	return nil
}

func adbResolve(ctx context.Context, c protocol.Config) ([]string, error) {
	if err := adbServerAvailable(ctx); err != nil {
		return nil, err
	}
	if c.ADBWirelessSerial != "" {
		return resolveWirelessADB(ctx, c, adbCommand)
	}
	stdout, _, err := adbClient(ctx, c, "get-state")
	if err != nil || strings.TrimSpace(string(stdout)) != "device" {
		return nil, fmt.Errorf("DEVICE_OFFLINE: selected ADB device is disconnected, unauthorized or unavailable")
	}
	return []string{"-s", c.ADBSerial}, nil
}

func adbIdentity(ctx context.Context, c protocol.Config) (protocol.Identity, error) {
	selector, err := adbResolve(ctx, c)
	if err != nil {
		return protocol.Identity{}, err
	}
	if c.ADBWirelessSerial == "" {
		serial, _, err := adbCommand(ctx, c, append(selector, "get-serialno")...)
		if err != nil || strings.TrimSpace(string(serial)) != c.ADBSerial {
			return protocol.Identity{}, fmt.Errorf("DEVICE_IDENTITY_MISMATCH: ADB serial")
		}
	}
	// All command text here is fixed installation introspection. User argv is
	// handled separately by adbExecutionRequest and cannot change the host tool.
	script := "id -u && id -un && uname -m && getprop ro.product.model && printf '%s\\n' \"$HOME\""
	stdout, _, err := adbCommand(ctx, c, append(selector, "shell", "-T", script)...)
	if err != nil {
		return protocol.Identity{}, fmt.Errorf("ADB_IDENTITY_UNAVAILABLE")
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(stdout), "\r\n", "\n"), "\n"), "\n")
	if len(lines) < 4 || lines[0] == "" || lines[1] == "" || lines[2] == "" {
		return protocol.Identity{}, fmt.Errorf("ADB_IDENTITY_UNAVAILABLE: incomplete shell identity")
	}
	home := ""
	if len(lines) >= 5 {
		home = lines[4]
	}
	// PID intentionally remains 0: each ADB shell is a new remote process; the
	// host adapter PID would falsely imply an Android endpoint process identity.
	return protocol.Identity{Account: lines[1], UID: lines[0], OS: "android", Arch: lines[2], Hostname: lines[3], Home: home, Supervision: "ADB client only; remote Android process termination unconfirmed"}, nil
}

func posixQuote(value string) (string, error) {
	if strings.ContainsRune(value, 0) {
		return "", fmt.Errorf("INVALID_ARGUMENT: NUL cannot be passed to Android shell")
	}
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'", nil
}

func adbExecutionRequest(c protocol.Config, r protocol.Request) (protocol.Request, error) {
	return adbExecutionRequestTarget(c, r, []string{"-s", c.ADBSerial})
}

func adbExecutionRequestTarget(c protocol.Config, r protocol.Request, selector []string) (protocol.Request, error) {
	if r.Cwd != "" || len(r.Env) != 0 {
		return protocol.Request{}, fmt.Errorf("UNSUPPORTED_GUARANTEE: ADB route does not implement cwd or environment overrides")
	}
	if r.Executable == "" {
		return protocol.Request{}, fmt.Errorf("EXECUTABLE_REQUIRED")
	}
	argv := append([]string{r.Executable}, r.Args...)
	quoted := make([]string, 0, len(argv))
	for _, arg := range argv {
		q, err := posixQuote(arg)
		if err != nil {
			return protocol.Request{}, err
		}
		quoted = append(quoted, q)
	}
	args := append(append([]string{}, selector...), "shell", "-T", "exec "+strings.Join(quoted, " "))
	return protocol.Request{Executable: c.ADBPath, Args: args, Env: adbEnvironment()}, nil
}

func executeADB(ctx context.Context, c protocol.Config, r protocol.Request, onStart func() error, progress ...func(protocol.Result) error) (protocol.Result, string) {
	request, err := adbExecutionRequest(c, r)
	if err != nil {
		return protocol.Result{Encoding: "raw-bytes", Error: err.Error()}, "failed"
	}
	selector, err := adbResolve(ctx, c)
	if err != nil {
		return protocol.Result{Encoding: "raw-bytes", Error: err.Error(), Termination: "command not dispatched to Android"}, "failed"
	}
	request, err = adbExecutionRequestTarget(c, r, selector)
	if err != nil {
		return protocol.Result{Encoding: "raw-bytes", Error: err.Error()}, "failed"
	}
	dispatched := false
	result, state := execute(ctx, request, func() error { dispatched = true; return onStart() }, progress...)
	if dispatched && (state == "cancelled" || state == "timed_out" || state == "outcome_unknown") {
		result.Termination = "host ADB client stopped; remote Android process termination unconfirmed"
		result.Error = "OUTCOME_UNKNOWN: " + state + " on ADB client does not establish remote command termination"
		return result, "outcome_unknown"
	}
	if dispatched && state == "failed" {
		stderr := strings.ToLower(strings.TrimSpace(string(result.Stderr)))
		if strings.HasPrefix(stderr, "adb:") || strings.HasPrefix(stderr, "error:") || strings.Contains(stderr, "device offline") {
			result.Termination = "remote Android process termination unconfirmed"
			result.Error = "OUTCOME_UNKNOWN: ADB transport failed after command dispatch"
			return result, "outcome_unknown"
		}
	}
	// A remote native exit is reported only when adb's shell protocol returns it.
	// The local supervisor must never be represented as Android containment.
	if dispatched {
		result.Termination = "ADB shell returned; remote descendant containment unavailable"
	}
	return result, state
}
