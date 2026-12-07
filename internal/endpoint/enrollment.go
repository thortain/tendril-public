package endpoint

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func readConfig(path string) (protocol.Config, error) {
	var c protocol.Config
	b, err := boundedRead(path, 64<<10)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if c.Broker == "" || c.ServerName == "" || c.Name == "" || c.Route == "" || c.Profile == "" {
		return c, fmt.Errorf("endpoint config requires broker, server_name, name, route and profile")
	}
	if c.Route == "adb" {
		if err := validateADBConfig(c); err != nil {
			return c, err
		}
	}
	paths := []string{path, c.CAFile, c.CertFile, c.KeyFile, c.StateDir}
	if c.TokenFile != "" {
		paths = append(paths, c.TokenFile)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return c, fmt.Errorf("config paths must be absolute")
		}
		p = filepath.Clean(p)
		if seen[p] {
			return c, fmt.Errorf("config paths must be distinct")
		}
		seen[p] = true
	}
	return c, nil
}

func trustedTLS(c protocol.Config) (*tls.Config, error) {
	b, err := boundedRead(c.CAFile, 64<<10)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("invalid broker CA")
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, ServerName: c.ServerName}, nil
}

func dial(c protocol.Config, t *tls.Config) (*grpc.ClientConn, error) {
	return grpc.NewClient(c.Broker, grpc.WithTransportCredentials(credentials.NewTLS(t)), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(int(maxRecordBytes)), grpc.MaxCallSendMsgSize(int(maxRecordBytes))))
}

func enroll(ctx context.Context, path string, c *protocol.Config) error {
	if _, err := os.Stat(c.CertFile); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if c.TokenFile == "" {
		return fmt.Errorf("certificate missing and token_file not configured")
	}
	csr, err := prepareCSR(path, *c)
	if err != nil {
		return err
	}
	token, err := boundedRead(c.TokenFile, 16<<10)
	if err != nil {
		return err
	}
	t, err := trustedTLS(*c)
	if err != nil {
		return err
	}
	conn, err := dial(*c, t)
	if err != nil {
		return err
	}
	defer conn.Close()
	enrollmentCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reply, err := protocol.Enroll(enrollmentCtx, conn, protocol.Enrollment{Token: strings.TrimSpace(string(token)), CSR: csr})
	if err != nil {
		return fmt.Errorf("enrollment failed: %w", err)
	}
	return saveEnrollment(path, c, reply)
}

// PrepareEnrollment creates only public enrollment.csr alongside the config.
// Private key material stays inside the endpoint's protected filesystem.
func PrepareEnrollment(configPath string) error {
	c, err := readConfig(configPath)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(c.StateDir, "endpoint.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	_, err = prepareCSR(configPath, c)
	return err
}

// CompleteEnrollment imports a public signed reply after the operator sent the
// CSR to the broker through an authenticated installation channel.
func CompleteEnrollment(configPath, replyPath string) error {
	c, err := readConfig(configPath)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(c.StateDir, "endpoint.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	data, err := boundedRead(replyPath, 128<<10)
	if err != nil {
		return err
	}
	var reply protocol.EnrollmentResult
	if err = json.Unmarshal(data, &reply); err != nil {
		return err
	}
	return saveEnrollment(configPath, &c, reply)
}

func prepareCSR(configPath string, c protocol.Config) ([]byte, error) {
	csrPath := filepath.Join(filepath.Dir(configPath), "enrollment.csr")
	for _, p := range []string{configPath, c.CAFile, c.CertFile, c.KeyFile, c.TokenFile} {
		if p != "" && filepath.Clean(p) == csrPath {
			return nil, fmt.Errorf("enrollment CSR path conflicts with configuration")
		}
	}
	keyPEM, err := os.ReadFile(c.KeyFile)
	if os.IsNotExist(err) {
		_, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		der, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return nil, e
		}
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		if e = os.MkdirAll(filepath.Dir(c.KeyFile), 0700); e != nil {
			return nil, e
		}
		if e = atomicWrite(c.KeyFile, keyPEM, 0600); e != nil {
			return nil, e
		}
	} else if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, fmt.Errorf("invalid local private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, fmt.Errorf("local key cannot sign enrollment request")
	}
	if existing, e := boundedRead(csrPath, 64<<10); e == nil {
		block, _ := pem.Decode(existing)
		if block == nil {
			return nil, fmt.Errorf("invalid existing enrollment CSR")
		}
		csr, e := x509.ParseCertificateRequest(block.Bytes)
		if e != nil {
			return nil, e
		}
		if e = csr.CheckSignature(); e != nil {
			return nil, e
		}
		public, e := x509.MarshalPKIXPublicKey(signer.Public())
		if e != nil {
			return nil, e
		}
		if !bytes.Equal(public, csr.RawSubjectPublicKeyInfo) {
			return nil, fmt.Errorf("existing enrollment CSR does not match local private key")
		}
		return existing, nil
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: c.Name}}, key)
	if err != nil {
		return nil, err
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})
	if err = atomicWrite(csrPath, encoded, 0600); err != nil {
		return nil, err
	}
	return encoded, nil
}

func saveEnrollment(path string, c *protocol.Config, reply protocol.EnrollmentResult) error {
	keyPEM, err := boundedRead(c.KeyFile, 64<<10)
	if err != nil {
		return err
	}
	t, err := trustedTLS(*c)
	if err != nil {
		return err
	}
	cert, err := tls.X509KeyPair(reply.Certificate, keyPEM)
	if err != nil {
		return fmt.Errorf("enrollment certificate does not match local key: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	if reply.Device.ID == "" || (c.DeviceID != "" && c.DeviceID != reply.Device.ID) || leaf.Subject.CommonName != reply.Device.ID || len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != c.Route || reply.Device.Route != c.Route || reply.Device.Profile != c.Profile {
		return fmt.Errorf("enrollment identity does not match configured route/profile")
	}
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: t.RootCAs, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("enrollment certificate is untrusted: %w", err)
	}
	// Save identity before certificate. A retry after an interrupted enrollment
	// reuses the local private key and the broker's idempotent token binding.
	c.DeviceID = reply.Device.ID
	c.Name = reply.Device.Name
	c.Capabilities = reply.Device.Capabilities
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err = atomicWrite(path, data, 0600); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(c.CertFile), 0700); err != nil {
		return err
	}
	if err = atomicWrite(c.CertFile, reply.Certificate, 0600); err != nil {
		return err
	}
	if c.TokenFile != "" {
		if err = os.Remove(c.TokenFile); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("enrolled but enrollment token cleanup failed: %w", err)
		}
	}
	c.TokenFile = ""
	data, err = json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, data, 0600)
}
