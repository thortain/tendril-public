package endpoint

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mkIdentity(t *testing.T, notAfter time.Time) (certFile, keyFile string, pub ed25519.PublicKey) {
	t.Helper()
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "dev-renew"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if e != nil {
		t.Fatal(e)
	}
	kb, e := x509.MarshalPKCS8PrivateKey(priv)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	certFile = filepath.Join(dir, "c.pem")
	keyFile = filepath.Join(dir, "k.pem")
	if e = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0600); e != nil {
		t.Fatal(e)
	}
	return certFile, keyFile, pub
}

func TestCertSwapWindowAndApply(t *testing.T) {
	certFile, keyFile, pub := mkIdentity(t, time.Now().Add(10*24*time.Hour))
	cs := &certSwap{certFile: certFile, keyFile: keyFile}
	cert, e := tls.LoadX509KeyPair(certFile, keyFile)
	if e != nil {
		t.Fatal(e)
	}
	leaf, e := x509.ParseCertificate(cert.Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	cs.cur, cs.leaf = cert, leaf
	if !cs.window() {
		t.Fatal("leaf 10 days from expiry must be inside the renewal window")
	}

	// A reissued chain: same CN and key, CA-style template with a new expiry.
	nt := time.Now().Add(90 * 24 * time.Hour)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "dev-renew"}, NotBefore: time.Now().Add(-5 * time.Minute), NotAfter: nt, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, mustSigner(t, keyFile))
	if e != nil {
		t.Fatal(e)
	}
	if e = cs.applyPEM(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); e != nil {
		t.Fatalf("apply: %v", e)
	}
	if cs.window() {
		t.Fatal("after renewal (90 days out) the window must be closed")
	}
	if _, e = os.Stat(certFile + ".new"); !os.IsNotExist(e) {
		t.Fatal("temp file left behind")
	}

	// Identity change must be refused, old chain kept.
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	tmpl2 := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "impostor"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: nt, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der2, e := x509.CreateCertificate(rand.Reader, tmpl2, tmpl2, other, mustSigner(t, keyFile))
	if e != nil {
		t.Fatal(e)
	}
	if e = cs.applyPEM(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der2})); e == nil {
		t.Fatal("identity change accepted")
	}
	if !cs.leaf.NotAfter.Equal(nt.Truncate(time.Second)) {
		t.Fatal("rejected apply changed state")
	}
}

func mustSigner(t *testing.T, keyFile string) ed25519.PrivateKey {
	t.Helper()
	b, e := os.ReadFile(keyFile)
	if e != nil {
		t.Fatal(e)
	}
	blk, _ := pem.Decode(b)
	k, e := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if e != nil {
		t.Fatal(e)
	}
	return k.(ed25519.PrivateKey)
}

func TestWindowBoundary(t *testing.T) {
	certFile, keyFile, _ := mkIdentity(t, time.Now().Add(60*24*time.Hour))
	cs := &certSwap{certFile: certFile, keyFile: keyFile}
	cert, _ := tls.LoadX509KeyPair(certFile, keyFile)
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	cs.cur, cs.leaf = cert, leaf
	if cs.window() {
		t.Fatal("90-day leaf at 60 days remaining must not renew yet")
	}
}
