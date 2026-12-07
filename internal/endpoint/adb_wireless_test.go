package endpoint

import (
	"context"
	"fmt"
	"google.golang.org/protobuf/encoding/protowire"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func pairedRegistry(t *testing.T) string {
	t.Helper()
	host := protowire.AppendTag(nil, 1, protowire.BytesType)
	host = protowire.AppendString(host, "adb-TEST123-abc")
	registry := protowire.AppendTag(nil, 1, protowire.BytesType)
	registry = protowire.AppendBytes(registry, host)
	path := filepath.Join(t.TempDir(), "adb_known_hosts.pb")
	if err := os.WriteFile(path, registry, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWirelessRecoveryRequiresExistingPairing(t *testing.T) {
	path := pairedRegistry(t)
	c := protocol.Config{ADBWirelessSerial: "TEST123", ADBKnownHostsFile: path}
	if !pairedADBService(c, "adb-TEST123-abc") {
		t.Fatal("known pairing not found")
	}
	if pairedADBService(c, "adb-TEST123-other") {
		t.Fatal("unpaired service accepted")
	}
	if err := os.WriteFile(path, []byte{0x0a, 0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	if pairedADBService(c, "adb-TEST123-abc") {
		t.Fatal("malformed pairing registry accepted")
	}
	_, err := resolveWirelessADB(context.Background(), c, func(_ context.Context, _ protocol.Config, args ...string) ([]byte, []byte, error) {
		if strings.Join(args, " ") != "mdns services" {
			t.Fatalf("unpaired discovery caused an operation: %v", args)
		}
		return []byte("adb-TEST123-abc _adb-tls-connect._tcp 192.168.50.10:37001"), nil, nil
	})
	if err == nil || !strings.Contains(err.Error(), "ADB_PAIRING_REQUIRED") {
		t.Fatalf("got %v", err)
	}
}

func TestWirelessDiscoveryRefusesUnsafeOrAmbiguousTargets(t *testing.T) {
	valid := "adb-TEST123-abc _adb-tls-connect._tcp 192.168.50.10:37001"
	for _, tc := range []struct{ name, input, want string }{
		{"private TLS", valid, ""},
		{"other device ignored", "adb-OTHER-abc _adb-tls-connect._tcp 192.168.50.11:37001\n" + valid, ""},
		{"pairing is not connection", "adb-TEST123-abc _adb-tls-pairing._tcp 192.168.50.10:37001", "DEVICE_OFFLINE"},
		{"legacy refused", "adb-TEST123-abc _adb._tcp 192.168.50.10:5555", "DEVICE_OFFLINE"},
		{"public refused", strings.ReplaceAll(valid, "192.168.50.10", "8.8.8.8"), "ADB_DISCOVERY_UNSAFE"},
		{"DNS refused", strings.ReplaceAll(valid, "192.168.50.10", "host.invalid"), "ADB_DISCOVERY_UNSAFE"},
		{"legacy port refused", strings.ReplaceAll(valid, "37001", "5555"), "ADB_DISCOVERY_UNSAFE"},
		{"serial prefix collision", strings.ReplaceAll(valid, "TEST123-", "TEST1234-"), "DEVICE_OFFLINE"},
		{"two advertisements", valid + "\n" + strings.ReplaceAll(valid, "abc", "def"), "ADB_DISCOVERY_AMBIGUOUS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := wirelessService(tc.input, "TEST123")
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}

func TestWirelessRecoveryBindsChangingPortToVerifiedTransport(t *testing.T) {
	c := protocol.Config{ADBPath: "configured-adb", ADBWirelessSerial: "TEST123", ADBKnownHostsFile: pairedRegistry(t)}
	for _, generation := range []struct{ port, transport string }{{"37001", "5"}, {"38123", "8"}} {
		connected := false
		var calls []string
		run := func(_ context.Context, _ protocol.Config, args ...string) ([]byte, []byte, error) {
			command := strings.Join(args, " ")
			calls = append(calls, command)
			switch {
			case command == "mdns services":
				return []byte("adb-TEST123-abc _adb-tls-connect._tcp 192.168.50.10:" + generation.port), nil, nil
			case command == "devices -l":
				if connected {
					return []byte("192.168.50.10:" + generation.port + " device product:test transport_id:" + generation.transport), nil, nil
				}
				return []byte("List of devices attached\nadb-OTHER-x._adb-tls-connect._tcp device transport_id:2"), nil, nil
			case command == "connect 192.168.50.10:"+generation.port:
				connected = true
				return []byte("connected"), nil, nil
			case command == "-t "+generation.transport+" shell -T getprop ro.serialno; settings get global adb_wifi_enabled":
				return []byte("TEST123\n1\n"), nil, nil
			default:
				t.Fatalf("unexpected operation: %s", command)
				return nil, nil, fmt.Errorf("unexpected")
			}
		}
		selector, err := resolveWirelessADB(context.Background(), c, run)
		if err != nil || !reflect.DeepEqual(selector, []string{"-t", generation.transport}) {
			t.Fatalf("selector %v: %v", selector, err)
		}
		request, err := adbExecutionRequestTarget(c, protocol.Request{Executable: "/system/bin/printf", Args: []string{"%s", "; touch /never"}}, selector)
		if err != nil || request.Args[0] != "-t" || request.Args[1] != generation.transport || request.Args[4] != "exec '/system/bin/printf' '%s' '; touch /never'" {
			t.Fatalf("unsafe dispatch: %+v %v", request, err)
		}
		if len(calls) != 5 {
			t.Fatalf("unexpected recovery operations: %v", calls)
		}
	}
}

func TestWirelessRecoveryDoesNotFallbackAfterDenialOrIdentityMismatch(t *testing.T) {
	for _, tc := range []struct{ name, devices, identity, want string }{
		{"unauthorized", "192.168.50.10:37001 unauthorized transport_id:7", "", "ADB_PAIRING_REQUIRED"},
		{"ambiguous", "192.168.50.10:37001 device transport_id:7\nadb-TEST123-abc._adb-tls-connect._tcp device transport_id:8", "", "ADB_DISCOVERY_AMBIGUOUS"},
		{"wrong hardware", "192.168.50.10:37001 device transport_id:7", "OTHER\n1", "DEVICE_IDENTITY_MISMATCH"},
		{"TLS disabled", "192.168.50.10:37001 device transport_id:7", "TEST123\n0", "ADB_TLS_REQUIRED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := func(_ context.Context, _ protocol.Config, args ...string) ([]byte, []byte, error) {
				switch strings.Join(args, " ") {
				case "mdns services":
					return []byte("adb-TEST123-abc _adb-tls-connect._tcp 192.168.50.10:37001"), nil, nil
				case "devices -l":
					return []byte(tc.devices), nil, nil
				case "-t 7 shell -T getprop ro.serialno; settings get global adb_wifi_enabled":
					return []byte(tc.identity), nil, nil
				default:
					t.Fatalf("denial caused unexpected connection/dispatch: %v", args)
					return nil, nil, fmt.Errorf("unexpected")
				}
			}
			selector, err := resolveWirelessADB(context.Background(), protocol.Config{ADBWirelessSerial: "TEST123", ADBKnownHostsFile: pairedRegistry(t)}, run)
			if selector != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v %v, want %s", selector, err, tc.want)
			}
		})
	}
}

func TestADBConfigRequiresExplicitSelectionMode(t *testing.T) {
	c := protocol.Config{ADBPath: filepath.Join(t.TempDir(), "adb"), Profile: "adb-shell", Capabilities: []string{"exec"}, ADBWirelessSerial: "TEST123", ADBKnownHostsFile: pairedRegistry(t)}
	if err := validateADBConfig(c); err != nil {
		t.Fatal(err)
	}
	c.ADBSerial = "fixed"
	if validateADBConfig(c) == nil {
		t.Fatal("ambiguous config accepted")
	}
	c.ADBSerial = ""
	c.ADBWirelessSerial = "bad; serial"
	if validateADBConfig(c) == nil {
		t.Fatal("invalid hardware pin accepted")
	}
}
