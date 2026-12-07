package broker

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/protocol"
)

func publicKeyDigest(spki []byte) string {
	h := sha256.Sum256(spki)
	return hex.EncodeToString(h[:])
}

func deviceCredentialMatches(d protocol.Device, cert *x509.Certificate) bool {
	return cert != nil && !d.Revoked && d.PublicKeySHA256 != "" &&
		cert.Subject.CommonName == d.ID && len(cert.Subject.OrganizationalUnit) == 1 && cert.Subject.OrganizationalUnit[0] == d.Route &&
		cert.Subject.SerialNumber == d.CredentialID && publicKeyDigest(cert.RawSubjectPublicKeyInfo) == d.PublicKeySHA256
}

// Migration requires an operator-selected public certificate, not whichever
// old credential connects first. Records already bound by enrollment are never
// overwritten by a stale migration entry. Missing or revoked identities fail.
func (h *Host) migrateLegacyCredentials() error {
	if len(h.cfg.LegacyDeviceCertificates) == 0 {
		return nil
	}
	roots := x509.NewCertPool()
	roots.AddCert(h.ca)
	for _, path := range h.cfg.LegacyDeviceCertificates {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("legacy_device_certificates must use absolute public certificate paths")
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, 65537))
		f.Close()
		if err != nil {
			return err
		}
		p, _ := pem.Decode(b)
		if len(b) > 65536 || p == nil || p.Type != "CERTIFICATE" {
			return fmt.Errorf("invalid legacy device certificate")
		}
		cert, err := x509.ParseCertificate(p.Bytes)
		if err != nil {
			return err
		}
		if len(cert.Subject.OrganizationalUnit) != 1 {
			return fmt.Errorf("legacy certificate must name one device route")
		}
		d, err := h.loadDevice(cert.Subject.CommonName, cert.Subject.OrganizationalUnit[0])
		if err != nil || d.Revoked {
			return fmt.Errorf("legacy device migration requires an existing, non-revoked identity")
		}
		if d.PublicKeySHA256 != "" {
			continue
		}
		if _, err = cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			return fmt.Errorf("legacy device certificate verification: %w", err)
		}
		d.CredentialID = cert.Subject.SerialNumber
		d.PublicKeySHA256 = publicKeyDigest(cert.RawSubjectPublicKeyInfo)
		if err = h.saveDevice(d); err != nil {
			return err
		}
	}
	// The durable binding no longer depends on the migration input files.
	// Clear the one-time list only after every selected record was secured.
	next := h.cfg
	next.LegacyDeviceCertificates = nil
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(h.cfg.StateDir, ".credential-migration-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(h.cfg.StateDir, "host.json")); err != nil {
		return err
	}
	h.cfg = next
	return nil
}
