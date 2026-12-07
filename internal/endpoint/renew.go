package endpoint

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"sync"
	"time"
)

// certSwap keeps the endpoint's client certificate live across long runs.
// Renewal travels over the endpoint's own authenticated stream; the new
// chain lands here atomically and serves the next dial, while the current
// connection keeps running on the old (still valid) session.
type certSwap struct {
	mu       sync.Mutex
	cur      tls.Certificate
	leaf     *x509.Certificate
	certFile string
	keyFile  string
}

const renewWindow = 30 * 24 * time.Hour

func (cs *certSwap) clientCert(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return &cs.cur, nil
}

// window reports whether the leaf should ask to renew: inside the last
// renewWindow of validity. An already-expired leaf answers true, but
// renewal itself cannot happen then — an expired identity must re-enroll,
// because the stream it would renew over no longer authenticates.
func (cs *certSwap) window() bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return time.Until(cs.leaf.NotAfter) < renewWindow
}

func (cs *certSwap) applyPEM(pemBytes []byte) error {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	// Write-then-rename keeps a crash from splitting the cert file; the
	// key file is untouched, so the identity (public key) cannot change.
	tmp := cs.certFile + ".new"
	if e := os.WriteFile(tmp, pemBytes, 0600); e != nil {
		return e
	}
	next, e := tls.LoadX509KeyPair(tmp, cs.keyFile)
	if e != nil {
		os.Remove(tmp)
		return fmt.Errorf("renewed certificate does not pair with device key: %w", e)
	}
	leaf, e := x509.ParseCertificate(next.Certificate[0])
	if e != nil {
		os.Remove(tmp)
		return e
	}
	if leaf.Subject.CommonName != cs.leaf.Subject.CommonName {
		os.Remove(tmp)
		return fmt.Errorf("renewed certificate changed device identity")
	}
	if time.Now().After(leaf.NotAfter) {
		os.Remove(tmp)
		return fmt.Errorf("renewed certificate is already expired")
	}
	if e := os.Rename(tmp, cs.certFile); e != nil {
		return e
	}
	cs.cur = next
	cs.leaf = leaf
	log.Printf("device certificate renewed until %s", leaf.NotAfter.UTC().Format(time.RFC3339))
	return nil
}
