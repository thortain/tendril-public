package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type wakeNetwork struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Source    net.IP `json:"-"`
	Broadcast net.IP `json:"-"`
}
type wakeSetting struct {
	MAC     string `json:"mac"`
	Network string `json:"network"`
}
type wakeReceipt struct {
	RequestID string    `json:"request_id"`
	SentAt    time.Time `json:"sent_at"`
	Message   string    `json:"message"`
}
type deviceControls struct {
	mu       sync.Mutex
	dir      string
	settings map[string]wakeSetting
	receipts map[string]wakeReceipt
	networks func() []wakeNetwork
	send     func(wakeNetwork, net.HardwareAddr) error
}

func newDeviceControls() *deviceControls {
	return &deviceControls{settings: map[string]wakeSetting{}, receipts: map[string]wakeReceipt{}, networks: privateWakeNetworks, send: sendWakePacket}
}
func wakeEligible(d protocol.Device) bool {
	return !d.Revoked && d.Route == "native" && (d.Identity.OS == "windows" || d.Identity.OS == "linux") && slices.Contains(d.Capabilities, "exec")
}
func (c *deviceControls) open(dir string) error {
	c.dir = dir
	path := filepath.Join(dir, "device-wake.json")
	if err := privateCheckTarget(path, false); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := privateSecureFile(f, path); err != nil {
		return err
	}
	b, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(b) > 65536 {
		return errors.New("invalid device wake settings size")
	}
	if err := json.Unmarshal(b, &c.settings); err != nil || c.settings == nil || len(c.settings) > 128 {
		return errors.New("invalid device wake settings")
	}
	for key, v := range c.settings {
		if len(key) != 64 || len(v.Network) > 80 || len(v.MAC) > 32 {
			return errors.New("invalid device wake setting")
		}
		if _, err := unicastMAC(v.MAC); err != nil {
			return err
		}
	}
	return nil
}
func (c *deviceControls) describe(d protocol.Device) map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	setting, configured := c.settings[deviceIdentity(d)]
	networks := c.networks()
	available := slices.ContainsFunc(networks, func(n wakeNetwork) bool { return n.ID == setting.Network })
	reason := ""
	switch {
	case !wakeEligible(d):
		reason = "Wake-on-LAN requires an unrevoked native Windows/Linux route with an exec grant."
	case len(networks) == 0:
		reason = "No active private IPv4 broadcast interface on this controller."
	case !configured:
		reason = "Configure the device's Ethernet MAC and the controller network first."
	case !available:
		reason = "The saved controller network is no longer available. Choose it again."
	}
	return map[string]any{"eligible": wakeEligible(d), "enabled": reason == "", "reason": reason, "configured": configured, "setting": setting, "networks": networks}
}
func unicastMAC(value string) (net.HardwareAddr, error) {
	mac, err := net.ParseMAC(value)
	if err != nil || len(mac) != 6 || mac[0]&1 != 0 || slices.Equal([]byte(mac), make([]byte, 6)) {
		return nil, errors.New("Enter a nonzero, unicast Ethernet MAC address (six bytes).")
	}
	return mac, nil
}
func (c *deviceControls) configure(d protocol.Device, macText, network string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !wakeEligible(d) {
		return errors.New("Wake configuration is unavailable for this route.")
	}
	key := deviceIdentity(d)
	copySettings := make(map[string]wakeSetting, len(c.settings))
	for k, v := range c.settings {
		copySettings[k] = v
	}
	if macText == "" && network == "" {
		delete(copySettings, key)
	} else {
		mac, err := unicastMAC(macText)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(c.networks(), func(n wakeNetwork) bool { return n.ID == network }) {
			return errors.New("Choose an active private controller network.")
		}
		copySettings[key] = wakeSetting{mac.String(), network}
	}
	if len(copySettings) > 128 {
		return errors.New("Wake configuration limit reached (128 routes).")
	}
	b, _ := json.Marshal(copySettings)
	if err := c.save(b); err != nil {
		return err
	}
	c.settings = copySettings
	return nil
}

// The launcher has already secured this dedicated directory. Keep wake settings
// out of browser storage and never publish a partially written settings file.
func (c *deviceControls) save(b []byte) error {
	if c.dir == "" {
		return errors.New("Protected wake settings storage is unavailable.")
	}
	if err := privateCheckTarget(c.dir, true); err != nil {
		return err
	}
	release, err := privateSecureDirectory(c.dir)
	if err != nil {
		return err
	}
	defer release()
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := privateVerifyRoot(root); err != nil {
		return err
	}
	name := "device-wake.json"
	tmp := ".wake-" + secret() + ".tmp"
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	defer f.Close()
	if err := privateSecureFile(f, filepath.Join(c.dir, tmp)); err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := privateCheckTarget(filepath.Join(c.dir, name), false); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	return privateSyncDirectory(c.dir)
}
func (c *deviceControls) wake(d protocol.Device, id string) (wakeReceipt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !wakeEligible(d) {
		return wakeReceipt{}, errors.New("Wake is unavailable for this route.")
	}
	key := deviceIdentity(d)
	now := time.Now().UTC()
	for k, v := range c.receipts {
		if now.Sub(v.SentAt) > 10*time.Minute {
			delete(c.receipts, k)
		}
	}
	if v, ok := c.receipts[key+":"+id]; ok {
		return v, nil
	}
	if len(c.receipts) >= 128 {
		return wakeReceipt{}, errors.New("Wake request limit reached. Wait before sending another packet.")
	}
	for k, v := range c.receipts {
		if len(k) > 64 && k[:64] == key && now.Sub(v.SentAt) < 10*time.Second {
			return wakeReceipt{}, errors.New("A wake packet was just sent. Wait for the device to reconnect.")
		}
	}
	setting, ok := c.settings[key]
	if !ok {
		return wakeReceipt{}, errors.New("Configure Wake-on-LAN first.")
	}
	mac, err := unicastMAC(setting.MAC)
	if err != nil {
		return wakeReceipt{}, err
	}
	for _, network := range c.networks() {
		if network.ID == setting.Network {
			if err := c.send(network, mac); err != nil {
				return wakeReceipt{}, fmt.Errorf("Wake packet could not be sent: %w", err)
			}
			out := wakeReceipt{id, now, "Wake packet sent. Hardware wake is unconfirmed; watch for the device to reconnect."}
			c.receipts[key+":"+id] = out
			return out, nil
		}
	}
	return wakeReceipt{}, errors.New("The configured private controller network is no longer available.")
}
func privateWakeNetworks() []wakeNetwork {
	result := []wakeNetwork{}
	interfaces, _ := net.Interfaces()
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagBroadcast == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, addr := range addresses {
			ip, subnet, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}
			ip = ip.To4()
			ones, bits := subnet.Mask.Size()
			if ip == nil || !ip.IsPrivate() || bits != 32 || ones < 8 || ones > 30 {
				continue
			}
			broadcast := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				broadcast[i] = ip[i] | ^subnet.Mask[i]
			}
			if !broadcast.IsPrivate() || !subnet.IP.IsPrivate() {
				continue
			}
			result = append(result, wakeNetwork{addr.String(), iface.Name + " · " + addr.String(), ip, broadcast})
		}
	}
	return result
}
func magicPacket(mac net.HardwareAddr) []byte {
	b := make([]byte, 102)
	for i := 0; i < 6; i++ {
		b[i] = 255
	}
	for i := 6; i < len(b); i += 6 {
		copy(b[i:i+6], mac)
	}
	return b
}
func sendWakePacket(network wakeNetwork, mac net.HardwareAddr) error {
	return sendMagicPacket(network, mac, 9)
}

func sendMagicPacket(network wakeNetwork, mac net.HardwareAddr, port int) error {
	c, err := net.DialUDP("udp4", &net.UDPAddr{IP: network.Source}, &net.UDPAddr{IP: network.Broadcast, Port: port})
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	n, err := c.Write(magicPacket(mac))
	if err == nil && n != 102 {
		return io.ErrShortWrite
	}
	return err
}
