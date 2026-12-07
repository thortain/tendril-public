package endpoint

import (
	"context"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/protobuf/encoding/protowire"
)

type adbCommandFunc func(context.Context, protocol.Config, ...string) ([]byte, []byte, error)

func validWirelessSerial(serial string) bool {
	if len(serial) == 0 || len(serial) > 128 {
		return false
	}
	for _, c := range serial {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

type adbService struct{ name, address string }

// ADB records explicitly paired service GUIDs in this public-metadata protobuf;
// no private ADB key or pairing code is read. Fail closed if the server account
// or registry is unavailable. Format: AdbKnownHosts.host_infos=1, HostInfo.guid=1.
func pairedADBService(c protocol.Config, service string) bool {
	path := c.ADBKnownHostsFile
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		path = filepath.Join(home, ".android", "adb_known_hosts.pb")
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64*1024 {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
	if err != nil || len(data) > 64*1024 {
		return false
	}
	matched := false
	for len(data) > 0 {
		number, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return false
		}
		data = data[n:]
		if number != 1 {
			n = protowire.ConsumeFieldValue(number, typ, data)
			if n < 0 {
				return false
			}
			data = data[n:]
			continue
		}
		if typ != protowire.BytesType {
			return false
		}
		host, n := protowire.ConsumeBytes(data)
		if n < 0 {
			return false
		}
		data = data[n:]
		guid := ""
		for len(host) > 0 {
			field, wire, size := protowire.ConsumeTag(host)
			if size < 0 {
				return false
			}
			host = host[size:]
			if field == 1 {
				if wire != protowire.BytesType || guid != "" {
					return false
				}
				value, length := protowire.ConsumeString(host)
				if length < 0 {
					return false
				}
				guid = value
				host = host[length:]
			} else {
				length := protowire.ConsumeFieldValue(field, wire, host)
				if length < 0 {
					return false
				}
				host = host[length:]
			}
		}
		if guid == service {
			matched = true
		}
	}
	return matched
}

// mDNS is an untrusted locator, never proof of device identity. Only one TLS
// connect service for the configured hardware pin may be used. Pairing and
// legacy TCP services, public IPs and DNS hostnames are not recovery targets.
func wirelessService(output, serial string) (adbService, error) {
	if !validWirelessSerial(serial) || len(output) > 64*1024 {
		return adbService{}, fmt.Errorf("ADB_DISCOVERY_INVALID")
	}
	var selected adbService
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[1] != "_adb-tls-connect._tcp" || !strings.HasPrefix(fields[0], "adb-"+serial+"-") {
			continue
		}
		if !validWirelessSerial(fields[0]) {
			return adbService{}, fmt.Errorf("ADB_DISCOVERY_INVALID: service name")
		}
		address, err := netip.ParseAddrPort(fields[2])
		if err != nil || address.Port() == 0 || address.Port() == 5555 || address.Addr().Zone() != "" || !(address.Addr().Unmap().IsPrivate() || address.Addr().IsLoopback()) {
			return adbService{}, fmt.Errorf("ADB_DISCOVERY_UNSAFE: private TLS address required")
		}
		candidate := adbService{fields[0], address.String()}
		if selected != (adbService{}) && selected != candidate {
			return adbService{}, fmt.Errorf("ADB_DISCOVERY_AMBIGUOUS: multiple services match; choose a fixed route")
		}
		selected = candidate
	}
	if selected == (adbService{}) {
		return selected, fmt.Errorf("DEVICE_OFFLINE: paired wireless service not discovered; check Wi-Fi and wireless debugging")
	}
	return selected, nil
}

// Pin an ADB transport, not a reusable IP:port. A disappearing transport must
// fail the operation, never retarget it. Transport IDs are scoped to the
// existing ADB server lifetime; replacing that server during work is unsupported.
func wirelessTransport(output string, service adbService) (string, error) {
	if len(output) > 64*1024 {
		return "", fmt.Errorf("ADB_DISCOVERY_INVALID: device list too large")
	}
	selected := ""
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimSuffix(fields[0], ".")
		if name != service.address && name != service.name+"._adb-tls-connect._tcp" {
			continue
		}
		if fields[1] != "device" {
			return "", fmt.Errorf("ADB_PAIRING_REQUIRED: selected wireless transport is unauthorized or offline")
		}
		id := ""
		for _, field := range fields[2:] {
			if strings.HasPrefix(field, "transport_id:") {
				if id != "" {
					return "", fmt.Errorf("ADB_DISCOVERY_INVALID: repeated transport ID")
				}
				id = strings.TrimPrefix(field, "transport_id:")
			}
		}
		n, err := strconv.ParseUint(id, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != id {
			return "", fmt.Errorf("ADB_DISCOVERY_INVALID: transport ID required")
		}
		if selected != "" && selected != id {
			return "", fmt.Errorf("ADB_DISCOVERY_AMBIGUOUS: multiple matching transports")
		}
		selected = id
	}
	return selected, nil
}

func resolveWirelessADB(ctx context.Context, c protocol.Config, run adbCommandFunc) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	services, _, err := run(ctx, c, "mdns", "services")
	if err != nil {
		return nil, fmt.Errorf("ADB_DISCOVERY_UNAVAILABLE: check local ADB mDNS support")
	}
	service, err := wirelessService(string(services), c.ADBWirelessSerial)
	if err != nil {
		return nil, err
	}
	if !pairedADBService(c, service.name) {
		return nil, fmt.Errorf("ADB_PAIRING_REQUIRED: selected service is not in the local ADB pairing registry")
	}
	selectTransport := func() (string, error) {
		devices, _, err := run(ctx, c, "devices", "-l")
		if err != nil {
			return "", fmt.Errorf("DEVICE_OFFLINE: local ADB device list unavailable")
		}
		return wirelessTransport(string(devices), service)
	}
	id, err := selectTransport()
	if err != nil {
		return nil, err
	}
	if id == "" {
		// No pairing, tcpip, reconnect, disconnect or server restart commands.
		// An already trusted TLS device can reconnect; an unpaired one fails.
		if _, _, err = run(ctx, c, "connect", service.address); err != nil {
			return nil, fmt.Errorf("ADB_PAIRING_REQUIRED: trusted wireless connection unavailable")
		}
		id, err = selectTransport()
		if err != nil {
			return nil, err
		}
		if id == "" {
			return nil, fmt.Errorf("DEVICE_OFFLINE: selected wireless transport did not connect")
		}
	}
	selector := []string{"-t", id}
	probe, _, err := run(ctx, c, "-t", id, "shell", "-T", "getprop ro.serialno; settings get global adb_wifi_enabled")
	identity := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(probe), "\r\n", "\n")), "\n")
	if err != nil || len(identity) != 2 || identity[0] != c.ADBWirelessSerial {
		return nil, fmt.Errorf("DEVICE_IDENTITY_MISMATCH: wireless hardware serial; command not dispatched")
	}
	if identity[1] != "1" {
		return nil, fmt.Errorf("ADB_TLS_REQUIRED: device wireless debugging is not enabled")
	}
	return selector, nil
}
