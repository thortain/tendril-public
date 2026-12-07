package broker

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/endpoint"
	"github.com/thortain/tendril-public/internal/management"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

type managementFixture struct {
	h        *Host
	config   string
	state    string
	endpoint protocol.Config
	device   protocol.Device
	key      ed25519.PrivateKey
	cert     []byte
}

func setupManagementFixture(t *testing.T) managementFixture {
	t.Helper()
	h := fixture(t)
	serverCert, err := tls.LoadX509KeyPair(filepath.Join(h.cfg.StateDir, "server.pem"), filepath.Join(h.cfg.StateDir, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(h.ca)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer(grpc.Creds(credentials.NewTLS(deviceTLSConfig(serverCert, pool))), grpc.MaxRecvMsgSize(protocol.ManagementMessageBytes))
	protocol.Register(s, h)
	protocol.RegisterManagement(s, h)
	go s.Serve(listener)
	t.Cleanup(s.Stop)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	enrollment := enrollCredential(t, h, "", key)
	dir := tempRoot(t)
	c := protocol.Config{Broker: listener.Addr().String(), ServerName: h.cfg.ServerName, DeviceID: enrollment.Device.ID, Name: "management-fixture", Route: "native", Profile: "operator", Capabilities: []string{"exec"}, CAFile: filepath.Join(h.cfg.StateDir, "ca.pem"), CertFile: filepath.Join(dir, "endpoint.pem"), KeyFile: filepath.Join(dir, "endpoint.key"), StateDir: filepath.Join(dir, "journal")}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	if err = os.WriteFile(c.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(c.CertFile, enrollment.Certificate, 0600); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(c)
	path := filepath.Join(dir, "endpoint.json")
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	return managementFixture{h: h, config: path, state: filepath.Join(dir, "operator"), endpoint: c, device: enrollment.Device, key: key, cert: enrollment.Certificate}
}
func (f managementFixture) grant(t *testing.T, enabled bool) {
	t.Helper()
	w := apiRequest(t, f.h, "/v1/management-grants", protocol.ManagementGrant{DeviceID: f.device.ID, Route: f.device.Route, ExpectedPublicKeySHA256: f.device.PublicKeySHA256, Enabled: enabled}, true)
	if w.Code != 200 {
		t.Fatalf("grant: HTTP %d %s", w.Code, w.Body.String())
	}
}
func (f managementFixture) pair(t *testing.T) (management.Connection, *client.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := management.Pair(ctx, f.config, f.state)
	if err != nil {
		t.Fatal(err)
	}
	p, err := management.WriteClientConfig(c)
	if err != nil {
		t.Fatal(err)
	}
	cli, err := client.New(p)
	if err != nil {
		t.Fatal(err)
	}
	return c, cli
}
func TestManagementPairingGrantAndRevocation(t *testing.T) {
	f := setupManagementFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := management.Pair(ctx, f.config, f.state); err == nil || !strings.Contains(err.Error(), "MANAGEMENT_NOT_AUTHORIZED") {
		t.Fatalf("enrollment became fleet authority: %v", err)
	}
	w := apiRequest(t, f.h, "/v1/management-grants", protocol.ManagementGrant{DeviceID: f.device.ID, Route: "native", ExpectedPublicKeySHA256: "wrong", Enabled: true}, true)
	if w.Code != 409 {
		t.Fatal("identity precondition ignored")
	}
	f.grant(t, true)
	c, cli := f.pair(t)
	id, err := management.Load(c)
	if err != nil {
		t.Fatal(err)
	}
	f.grant(t, true)
	f.pair(t)
	same, _ := management.Load(c)
	if id.ID != same.ID || !bytes.Equal(id.Key, same.Key) || !bytes.Equal(id.Certificate, same.Certificate) {
		t.Fatal("repeat setup replaced identity")
	}
	operatorKey, _ := pem.Decode(id.Key)
	parsedKey, err := x509.ParsePKCS8PrivateKey(operatorKey.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(parsedKey.(ed25519.PrivateKey), f.key) {
		t.Fatal("copied endpoint key")
	}
	var devices []protocol.Device
	if err = cli.Call(ctx, "GET", "/v1/devices", nil, &devices); err != nil || len(devices) != 1 {
		t.Fatalf("native discovery: %v", err)
	}
	if err = cli.Call(ctx, "POST", "/v1/management-grants", protocol.ManagementGrant{DeviceID: f.device.ID, Route: "native", ExpectedPublicKeySHA256: f.device.PublicKeySHA256, Enabled: true}, nil); err == nil {
		t.Fatal("remote operator minted a local-only grant")
	}
	conn, _, err := management.Connect(c)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = protocol.CallManagement(ctx, conn, protocol.ManagementRequest{Method: "GET", Path: "/v1/devices"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"https://example.invalid/v1/devices", "//example.invalid/v1/devices", "/v1/\\evil"} {
		if _, err = protocol.CallManagement(ctx, conn, protocol.ManagementRequest{Method: "GET", Path: path}); err == nil {
			t.Fatalf("accepted path %q", path)
		}
	}
	f.grant(t, false)
	result, err := protocol.CallManagement(ctx, conn, protocol.ManagementRequest{Method: "GET", Path: "/v1/devices"})
	if err == nil && result.Status != 403 {
		t.Fatal("revocation did not stop established channel")
	}
	if _, err = protocol.RenewManagement(ctx, conn); err == nil {
		t.Fatal("revoked identity renewed")
	}
	f.grant(t, true)
	if err = cli.Call(ctx, "GET", "/v1/devices", nil, &devices); err == nil {
		t.Fatal("old grant resurrected")
	}
	f.pair(t)
	replacement, _ := management.Load(c)
	if replacement.ID == id.ID {
		t.Fatal("reauthorization reused revoked generation")
	}
	// Same-key endpoint re-enrollment also revokes prior management permission.
	enrollCredential(t, f.h, f.device.ID, f.key)
	if err = cli.Call(ctx, "GET", "/v1/devices", nil, &devices); err == nil {
		t.Fatal("new endpoint generation inherited old grant")
	}
}

func TestManagementRenewalAndPersistentAuthorization(t *testing.T) {
	f := setupManagementFixture(t)
	f.grant(t, true)
	c, cli := f.pair(t)
	id, err := management.Load(c)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := pem.Decode(id.Certificate)
	cert, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	// Force the otherwise valid current credential into its renewal interval.
	cert.NotAfter = time.Now().Add(time.Hour)
	der, err := x509.CreateCertificate(rand.Reader, cert, f.h.ca, cert.PublicKey, f.h.key)
	if err != nil {
		t.Fatal(err)
	}
	nearExpiry := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err = management.SaveCertificate(c, id, protocol.ManagementIdentity{ID: id.ID, Certificate: nearExpiry}); err != nil {
		t.Fatal(err)
	}
	f.h.mu.Lock()
	rec, err := f.h.managementIdentity(cert)
	if err != nil {
		f.h.mu.Unlock()
		t.Fatal(err)
	}
	rec.Certificate = nearExpiry
	b, _ := json.Marshal(rec)
	_, err = f.h.db.Exec("UPDATE management_identities SET data=? WHERE k=?", b, id.ID)
	f.h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var devices []protocol.Device
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = cli.Call(ctx, "GET", "/v1/devices", nil, &devices); err != nil {
		t.Fatal(err)
	}
	renewed, err := management.Load(c)
	if err != nil {
		t.Fatal(err)
	}
	if renewed.ID != id.ID || !bytes.Equal(renewed.Key, id.Key) || bytes.Equal(renewed.Certificate, nearExpiry) {
		t.Fatal("renewal lost identity or did not persist a new certificate")
	}
	p, _ = pem.Decode(renewed.Certificate)
	cert, err = x509.ParseCertificate(p.Bytes)
	if err != nil || time.Until(cert.NotAfter) < 60*24*time.Hour {
		t.Fatal("renewal did not extend validity")
	}
	// No requests are in flight. Reopen the durable broker registry and verify
	// the same identity against its persisted source grant and enrollment.
	if err = f.h.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(f.h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err = reopened.managementIdentity(cert); err != nil {
		t.Fatal("management identity/grant did not survive reopen", err)
	}
}
func TestManagementCannotUseEndpointCertificateOrSameKey(t *testing.T) {
	f := setupManagementFixture(t)
	f.grant(t, true)
	ca, err := os.ReadFile(f.endpoint.CAFile)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(f.endpoint.CertFile, f.endpoint.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := management.Dial(f.endpoint.Broker, f.endpoint.ServerName, ca, cert)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := protocol.CallManagement(ctx, conn, protocol.ManagementRequest{Method: "GET", Path: "/v1/devices"})
	if err == nil && r.Status != 403 {
		t.Fatal("endpoint certificate accepted as management")
	}
	csr, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{}}, f.key)
	if _, err = protocol.PairManagement(ctx, conn, protocol.ManagementPairRequest{CSR: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})}); err == nil {
		t.Fatal("same endpoint key accepted")
	}
	anonymous, err := management.Dial(f.endpoint.Broker, f.endpoint.ServerName, ca, tls.Certificate{})
	if err != nil {
		t.Fatal(err)
	}
	defer anonymous.Close()
	if _, err = protocol.CallManagement(ctx, anonymous, protocol.ManagementRequest{Method: "GET", Path: "/v1/devices"}); err == nil {
		t.Fatal("unauthenticated caller accepted")
	}
}
func TestManagementNativeCommandAndRepeatSetup(t *testing.T) {
	f := setupManagementFixture(t)
	f.grant(t, true)
	c, cli := f.pair(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	endCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- endpoint.Run(endCtx, f.config) }()
	defer func() {
		stop()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("endpoint did not stop")
		}
	}()
	for {
		var devices []protocol.Device
		if err := cli.Call(ctx, "GET", "/v1/devices", nil, &devices); err != nil {
			t.Fatal(err)
		}
		if len(devices) == 1 && devices[0].Online {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("endpoint failed: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	exe, args := "/bin/sh", []string{"-c", "printf native-management-verified"}
	if runtime.GOOS == "windows" {
		exe = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		args = []string{"/d", "/c", "echo native-management-verified"}
	}
	req := protocol.Request{Version: protocol.Version, RequestID: "management-fixture-once", DeviceID: f.device.ID, Route: "native", Profile: "operator", Operation: "exec", Executable: exe, Args: args, TimeoutMS: 5000}
	j, err := cli.Submit(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	j, err = cli.Wait(ctx, j, 10*time.Second)
	if err != nil || j.State != "succeeded" || strings.TrimSpace(string(j.Result.Stdout)) != "native-management-verified" {
		t.Fatalf("command: state=%s err=%v result=%+v", j.State, err, j.Result)
	}
	again, err := cli.Submit(ctx, req)
	if err != nil || again.ID != j.ID {
		t.Fatal("retained request ID was not preserved")
	}
	// Remove endpoint private-key access after initial setup. Repeat uses only
	// the independent operator identity, not the endpoint's long-lived key.
	if err = os.Rename(f.endpoint.KeyFile, f.endpoint.KeyFile+".held"); err != nil {
		t.Fatal(err)
	}
	f.pair(t)
	if _, err = management.Load(c); err != nil {
		t.Fatal(err)
	}
}
