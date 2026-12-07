package broker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// These clients use actual certificates issued by the broker under test and
// real loopback mTLS, rather than bypassing authentication with device records.
func credentialDialer(t *testing.T, h *Host) func(ed25519.PrivateKey, []byte, protocol.Device) (grpc.ClientStream, protocol.Message, error) {
	t.Helper()
	serverCert, e := tls.LoadX509KeyPair(filepath.Join(h.cfg.StateDir, "server.pem"), filepath.Join(h.cfg.StateDir, "server.key"))
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(h.ca)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	gs := grpc.NewServer(grpc.Creds(credentials.NewTLS(deviceTLSConfig(serverCert, roots))))
	protocol.Register(gs, h)
	go gs.Serve(ln)
	t.Cleanup(gs.Stop)
	return func(key ed25519.PrivateKey, certPEM []byte, d protocol.Device) (grpc.ClientStream, protocol.Message, error) {
		p, _ := pem.Decode(certPEM)
		if p == nil {
			t.Fatal("missing test certificate")
		}
		cc, e := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, ServerName: h.cfg.ServerName, RootCAs: roots, Certificates: []tls.Certificate{{Certificate: [][]byte{p.Bytes}, PrivateKey: key}}})))
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { cc.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		t.Cleanup(cancel)
		stream, e := protocol.Connect(ctx, cc)
		if e != nil {
			return nil, protocol.Message{}, e
		}
		if e = protocol.Send(stream, protocol.Message{Kind: "hello", Device: &d}); e != nil {
			return stream, protocol.Message{}, e
		}
		welcome, e := protocol.Recv(stream)
		return stream, welcome, e
	}
}

func enrollCredential(t *testing.T, h *Host, id string, key ed25519.PrivateKey) protocol.EnrollmentResult {
	t.Helper()
	w := apiRequest(t, h, "/v1/enrollments", EnrollmentSpec{DeviceID: id, Name: "credential-test", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}, true)
	if w.Code != 201 {
		t.Fatalf("ticket HTTP %d", w.Code)
	}
	var ticket struct {
		Token string `json:"token"`
	}
	if e := json.Unmarshal(w.Body.Bytes(), &ticket); e != nil {
		t.Fatal(e)
	}
	csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if e != nil {
		t.Fatal(e)
	}
	result, e := h.Enroll(context.Background(), protocol.Enrollment{Token: ticket.Token, CSR: csr})
	if e != nil {
		t.Fatal(e)
	}
	return result
}

func TestReenrollmentInvalidatesOldCredentialsAndStreams(t *testing.T) {
	h := fixture(t)
	dial := credentialDialer(t, h)
	_, keyA, _ := ed25519.GenerateKey(rand.Reader)
	first := enrollCredential(t, h, "", keyA)
	old, _, e := dial(keyA, first.Certificate, first.Device)
	if e != nil {
		t.Fatal(e)
	}
	w := apiRequest(t, h, "/v1/revoke", map[string]string{"device_id": first.Device.ID, "route": "native"}, true)
	if w.Code != 200 {
		t.Fatal("revoke failed")
	}
	if _, e = protocol.Recv(old); e == nil {
		t.Fatal("revoked stream remained usable")
	}
	// Same-key re-enrollment must also revoke the old certificate generation.
	second := enrollCredential(t, h, first.Device.ID, keyA)
	if _, _, e = dial(keyA, first.Certificate, first.Device); e == nil {
		t.Fatal("revoked certificate revived after same-key re-enrollment")
	}
	secondStream, _, e := dial(keyA, second.Certificate, second.Device)
	if e != nil {
		t.Fatal(e)
	}
	_, keyB, _ := ed25519.GenerateKey(rand.Reader)
	third := enrollCredential(t, h, first.Device.ID, keyB)
	if _, e = protocol.Recv(secondStream); e == nil {
		t.Fatal("replaced credential kept its old stream")
	}
	if _, _, e = dial(keyA, second.Certificate, second.Device); e == nil {
		t.Fatal("old key authenticated after key rotation")
	}
	oldPEM, _ := pem.Decode(second.Certificate)
	oldLeaf, _ := x509.ParseCertificate(oldPEM.Bytes)
	if e = h.renewStream(&connection{device: second.Device, out: make(chan protocol.Message, 1)}, oldLeaf); e == nil {
		t.Fatal("old credential renewed after replacement")
	}
	third.Device.Version = "known-build"
	current, welcome, e := dial(keyB, third.Certificate, third.Device)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(current, protocol.Message{Kind: "renew", Epoch: welcome.Epoch}); e != nil {
		t.Fatal(e)
	}
	renewed, e := protocol.Recv(current)
	if e != nil || renewed.Kind != "cert" {
		t.Fatalf("renew current identity: %v", e)
	}
	p, _ := pem.Decode([]byte(renewed.CertPEM))
	leaf, e := x509.ParseCertificate(p.Bytes)
	if e != nil {
		t.Fatal(e)
	}
	d, e := h.loadDevice(third.Device.ID, "native")
	if e != nil || !deviceCredentialMatches(d, leaf) {
		t.Fatal("renewal lost the active key or generation binding")
	}
	// An older binary with no version announcement must clear stale metadata.
	third.Device.Version = ""
	if _, _, e = dial(keyB, []byte(renewed.CertPEM), third.Device); e != nil {
		t.Fatal(e)
	}
	d, e = h.loadDevice(third.Device.ID, "native")
	if e != nil || d.Version != "" {
		t.Fatal("missing version announcement retained an obsolete build")
	}
}

func TestLegacyCredentialMigrationIsExplicitAndDurable(t *testing.T) {
	h := fixture(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(101), Subject: pkix.Name{CommonName: "legacy", OrganizationalUnit: []string{"native"}}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, h.ca, key.Public(), h.key)
	if e != nil {
		t.Fatal(e)
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	d := protocol.Device{ID: "legacy", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e = h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	dial := credentialDialer(t, h)
	if _, _, e = dial(key, cert, d); e == nil {
		t.Fatal("unbound legacy certificate was trusted on first use")
	}
	publicPath := filepath.Join(tempRoot(t), "selected-device.pem")
	if e = os.WriteFile(publicPath, cert, 0600); e != nil {
		t.Fatal(e)
	}
	h.cfg.LegacyDeviceCertificates = []string{publicPath}
	if e = h.migrateLegacyCredentials(); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(h.cfg.StateDir, "host.json"))
	if e != nil {
		t.Fatal(e)
	}
	var persisted Config
	if e = json.Unmarshal(b, &persisted); e != nil {
		t.Fatal(e)
	}
	if len(persisted.LegacyDeviceCertificates) != 0 {
		t.Fatal("migration input paths were not consumed")
	}
	if e = os.Remove(publicPath); e != nil {
		t.Fatal(e)
	}
	if _, _, e = dial(key, cert, d); e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(persisted)
	if e != nil {
		t.Fatalf("restart still depended on migration certificate: %v", e)
	}
	defer reopened.Close()
	leaf, _ := x509.ParseCertificate(der)
	bound, e := reopened.loadDevice(d.ID, d.Route)
	if e != nil || !deviceCredentialMatches(bound, leaf) {
		t.Fatal("migrated binding did not survive restart")
	}
}

func TestRevokeDistinguishesNeverSentFromDeliveredQueued(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: "dispatch-test", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	delivered := protocol.Job{ID: "delivered", Digest: "test", Request: protocol.Request{RequestID: "delivered", DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec"}, State: "queued", DispatchState: "never", Created: now, Updated: now}
	if e := h.saveJob(delivered); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, d.ID, d.Route)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, e := protocol.Connect(ctx, cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Device: &d}); e != nil {
		t.Fatal(e)
	}
	welcome, e := protocol.Recv(stream)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Epoch: welcome.Epoch}); e != nil {
		t.Fatal(e)
	}
	message, e := protocol.Recv(stream)
	if e != nil || message.Kind != "job" {
		t.Fatalf("job not delivered: %v", e)
	}
	stored, e := h.loadJob(delivered.ID)
	if e != nil || stored.DispatchState != "issued" {
		t.Fatal("delivery was not durably marked before send")
	}
	never := delivered
	never.ID = "never"
	never.Request.RequestID = "never"
	if e = h.saveJob(never); e != nil {
		t.Fatal(e)
	}
	legacy := delivered
	legacy.ID = "legacy"
	legacy.Request.RequestID = "legacy"
	legacy.DispatchState = ""
	if e = h.saveJob(legacy); e != nil {
		t.Fatal(e)
	}
	w := apiRequest(t, h, "/v1/revoke", map[string]string{"device_id": d.ID, "route": d.Route}, true)
	if w.Code != 200 {
		t.Fatal("revoke failed")
	}
	for id, want := range map[string]string{"delivered": "outcome_unknown", "never": "cancelled", "legacy": "outcome_unknown"} {
		j, e := h.loadJob(id)
		if e != nil || j.State != want {
			t.Fatalf("%s: got %s want %s: %v", id, j.State, want, e)
		}
	}
}
