package endpoint

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestOfflineEnrollmentKeepsKeyAndRejectsWrongBinding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	c := protocol.Config{Broker: "127.0.0.1:1", ServerName: "fixture", CAFile: filepath.Join(dir, "ca.pem"), CertFile: filepath.Join(dir, "device.pem"), KeyFile: filepath.Join(dir, "key.pem"), StateDir: filepath.Join(dir, "state"), Name: "fixture", Route: "termux", Profile: "termux-uid", Capabilities: []string{"exec"}}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(c.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600)
	data, _ := json.Marshal(c)
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = PrepareEnrollment(path); err != nil {
		t.Fatal(err)
	}
	firstKey, _ := os.ReadFile(c.KeyFile)
	firstCSR, _ := os.ReadFile(filepath.Join(dir, "enrollment.csr"))
	if err = PrepareEnrollment(path); err != nil {
		t.Fatal(err)
	}
	secondKey, _ := os.ReadFile(c.KeyFile)
	secondCSR, _ := os.ReadFile(filepath.Join(dir, "enrollment.csr"))
	if !bytes.Equal(firstKey, secondKey) || !bytes.Equal(firstCSR, secondCSR) {
		t.Fatal("retry rotated local enrollment identity")
	}
	block, _ := pem.Decode(firstCSR)
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err = csr.CheckSignature(); err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "device-fixture", OrganizationalUnit: []string{c.Route}}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	signed, err := x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	reply := protocol.EnrollmentResult{Device: protocol.Device{ID: "device-fixture", Name: "fixture", Route: "adb", Profile: c.Profile, Capabilities: c.Capabilities}, Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: signed})}
	replyPath := filepath.Join(dir, "public-reply.json")
	writeReply := func() {
		data, _ := json.Marshal(reply)
		if err := os.WriteFile(replyPath, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeReply()
	if err = CompleteEnrollment(path, replyPath); err == nil {
		t.Fatal("wrong route was accepted")
	}
	if _, err = os.Stat(c.CertFile); !os.IsNotExist(err) {
		t.Fatal("rejected reply persisted certificate")
	}
	reply.Device.Route = c.Route
	writeReply()
	if err = CompleteEnrollment(path, replyPath); err != nil {
		t.Fatal(err)
	}
	enrolled, err := readConfig(path)
	if err != nil || enrolled.DeviceID != "device-fixture" || enrolled.TokenFile != "" {
		t.Fatalf("public enrollment completion did not persist binding: %+v %v", enrolled, err)
	}
	keyAfter, _ := os.ReadFile(c.KeyFile)
	if !bytes.Equal(firstKey, keyAfter) {
		t.Fatal("completion changed local private key")
	}
}
