package endpoint

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Explicit emulator-only acceptance fixture. The operator owns the existing
// ADB server, normal pairing and a loopback-only forward to the emulator's TLS
// port. Only the mDNS address is translated across emulator NAT; discovery,
// pairing registry, connect, transport verification and execution are real.
// No reboot, shutdown, pairing, forward or disconnect is performed by this test.
func TestWirelessADBLiveEmulatorRecovery(t *testing.T) {
	path, port := os.Getenv("TENDRIL_TEST_ADB"), os.Getenv("TENDRIL_TEST_EMULATOR_TLS_PORT")
	if path == "" || port == "" {
		t.Skip("requires an explicitly prepared emulator TLS fixture")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1024 || n > 65535 || n == 5555 {
		t.Fatal("invalid fixture port")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := protocol.Config{ADBPath: path, ADBSerial: "emulator-5554"}
	if err := adbServerAvailable(ctx); err != nil {
		t.Fatal(err)
	}
	serial, _, err := adbClient(ctx, c, "shell", "-T", "getprop ro.serialno")
	if err != nil || !strings.HasPrefix(string(serial), "EMULATOR") {
		t.Fatal("fixture is not the selected emulator")
	}
	c.ADBWirelessSerial = strings.TrimSpace(string(serial))
	c.ADBSerial = ""
	run := func(ctx context.Context, c protocol.Config, args ...string) ([]byte, []byte, error) {
		out, stderr, err := adbCommand(ctx, c, args...)
		if err == nil && strings.Join(args, " ") == "mdns services" {
			service, e := wirelessService(string(out), c.ADBWirelessSerial)
			if e != nil {
				return nil, nil, e
			}
			_, advertisedPort, e := net.SplitHostPort(service.address)
			if e != nil || advertisedPort != port {
				t.Fatal("fixture forward no longer matches advertised TLS port")
			}
			out = []byte(service.name + " _adb-tls-connect._tcp 127.0.0.1:" + port + "\n")
		}
		return out, stderr, err
	}
	selector, err := resolveWirelessADB(ctx, c, run)
	if err != nil {
		t.Fatal(err)
	}
	request, err := adbExecutionRequestTarget(c, protocol.Request{Executable: "/system/bin/printf", Args: []string{"%s", "TENDRIL_TLS_RECOVERY"}}, selector)
	if err != nil {
		t.Fatal(err)
	}
	result, state := execute(ctx, request, func() error { return nil })
	if state != "succeeded" || string(result.Stdout) != "TENDRIL_TLS_RECOVERY" {
		t.Fatalf("bounded TLS command failed: %s", state)
	}
	t.Log("Real paired TLS reconnection, pinned transport and literal Android command verified; mDNS address translated across emulator NAT.")
}
