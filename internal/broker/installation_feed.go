package broker

import (
	"crypto/x509"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
)

var releaseObject = regexp.MustCompile("^artifact-[0-9a-f]{64}[.]bin$")

// The publisher controls a dedicated directory. Only an enrolled management
// identity can fetch the signed manifest and immutable release objects.
func (h *Host) serveInstallationFeed(s grpc.ServerStream, cert *x509.Certificate, m protocol.Message) error {
	if m.Version != protocol.Version || m.Device == nil || (m.ReleaseFile != "installation.json" && !releaseObject.MatchString(m.ReleaseFile)) {
		return errors.New("invalid installation object")
	}
	authorized := func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		d, err := h.loadDevice(cert.Subject.CommonName, cert.Subject.OrganizationalUnit[0])
		return err == nil && deviceCredentialMatches(d, cert) && d.ID == m.Device.ID && d.Route == m.Device.Route && d.Profile == m.Device.Profile && d.Route != "adb" && protocol.CapabilityAllowed(d.Capabilities, "installation.update") && protocol.CapabilityAllowed(d.Capabilities, "exec")
	}
	if !authorized() {
		return errors.New("installation feed denied")
	}
	root, err := os.OpenRoot(filepath.Join(h.cfg.StateDir, "releases"))
	if err != nil {
		return errors.New("release feed unavailable")
	}
	defer root.Close()
	st, err := root.Lstat(m.ReleaseFile)
	if err != nil || !st.Mode().IsRegular() {
		return errors.New("release object unavailable")
	}
	f, err := root.Open(m.ReleaseFile)
	if err != nil {
		return errors.New("release object unavailable")
	}
	defer f.Close()
	st, err = f.Stat()
	limit := int64(256 << 20)
	if m.ReleaseFile == "installation.json" {
		limit = 1 << 20
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit {
		return errors.New("invalid release object")
	}
	if err = protocol.Send(s, protocol.Message{Kind: "installation-feed-welcome", BrokerID: h.cfg.BrokerID}); err != nil {
		return err
	}
	buf := make([]byte, 24<<10)
	for sent := int64(0); sent < st.Size(); {
		if sent%(24<<20) == 0 && !authorized() {
			return errors.New("installation feed authorization changed")
		}
		n, err := io.ReadFull(f, buf[:min(int64(len(buf)), st.Size()-sent)])
		if err != nil {
			return errors.New("release object changed during transfer")
		}
		if err = protocol.Send(s, protocol.Message{Kind: "installation-bytes", Data: buf[:n]}); err != nil {
			return err
		}
		sent += int64(n)
	}
	return nil
}
