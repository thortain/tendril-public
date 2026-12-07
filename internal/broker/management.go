package broker

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

const managementSchema = `CREATE TABLE IF NOT EXISTS management_grants(k TEXT PRIMARY KEY,data BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS management_identities(k TEXT PRIMARY KEY,pair_key TEXT UNIQUE NOT NULL,data BLOB NOT NULL);`

type managementGrant struct {
	ID, DeviceID, Route, SourceKey, SourceGeneration string
	Enabled                                          bool
}
type managementRecord struct {
	ID, GrantID, DeviceID, Route, PublicKey string
	Certificate                             []byte
}
type managementPrincipal struct{}

func verifiedManagementPeer(ctx context.Context) (*x509.Certificate, error) {
	p, ok := peer.FromContext(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "mTLS required")
	}
	t, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(t.State.VerifiedChains) == 0 || len(t.State.PeerCertificates) == 0 {
		return nil, status.Error(codes.Unauthenticated, "mTLS required")
	}
	c := t.State.PeerCertificates[0]
	if time.Now().Before(c.NotBefore) || !time.Now().Before(c.NotAfter) {
		return nil, status.Error(codes.Unauthenticated, "certificate expired or not yet valid")
	}
	return c, nil
}

// Caller holds h.mu. Both source key and enrollment generation are bound: a
// same-key re-enrollment does not silently inherit management permission.
func (h *Host) loadManagementGrant(device, route string) (g managementGrant, err error) {
	var b []byte
	err = h.db.QueryRow("SELECT data FROM management_grants WHERE k=?", deviceKey(device, route)).Scan(&b)
	if err == nil {
		err = json.Unmarshal(b, &g)
	}
	if err != nil || !g.Enabled {
		return g, status.Error(codes.PermissionDenied, "MANAGEMENT_NOT_AUTHORIZED")
	}
	d, e := h.loadDevice(device, route)
	if e != nil || d.Revoked || g.SourceKey != d.PublicKeySHA256 || g.SourceGeneration != d.CredentialID {
		return g, status.Error(codes.PermissionDenied, "MANAGEMENT_SOURCE_REVOKED")
	}
	return g, nil
}
func (h *Host) authorizeManagement(w http.ResponseWriter, r *http.Request) {
	// Only the existing local controller operator may grant/revoke this role.
	if r.Context().Value(managementPrincipal{}) != nil {
		fail(w, 403, errors.New("LOCAL_OPERATOR_REQUIRED"))
		return
	}
	var in protocol.ManagementGrant
	if err := decode(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	d, err := h.loadDevice(in.DeviceID, in.Route)
	if err != nil || d.Revoked || d.PublicKeySHA256 == "" || in.ExpectedPublicKeySHA256 != d.PublicKeySHA256 {
		fail(w, 409, errors.New("MANAGEMENT_IDENTITY_PRECONDITION"))
		return
	}
	g := managementGrant{ID: ID(), DeviceID: d.ID, Route: d.Route, SourceKey: d.PublicKeySHA256, SourceGeneration: d.CredentialID, Enabled: in.Enabled}
	// Identical repeated authorization preserves the grant. Disabling then
	// enabling always changes it and invalidates all previously paired keys.
	if old, e := h.loadManagementGrant(d.ID, d.Route); e == nil && in.Enabled {
		g = old
	}
	b, _ := json.Marshal(g)
	if _, err = h.db.Exec("INSERT INTO management_grants(k,data) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", deviceKey(d.ID, d.Route), b); err != nil {
		fail(w, 500, err)
		return
	}
	jsonReply(w, 200, map[string]any{"device_id": d.ID, "route": d.Route, "enabled": g.Enabled, "grant_id": g.ID})
}

func (h *Host) issueManagement(rec managementRecord, pub any) (managementRecord, error) {
	now := time.Now().UTC()
	end := now.AddDate(0, 3, 0)
	if end.After(h.ca.NotAfter) {
		end = h.ca.NotAfter
	}
	template := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(ID())), Subject: pkix.Name{CommonName: rec.ID, OrganizationalUnit: []string{"management"}, SerialNumber: rec.GrantID}, NotBefore: now.Add(-time.Minute), NotAfter: end, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, h.ca, pub, h.key)
	if err == nil {
		rec.Certificate = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	return rec, err
}
func (h *Host) ManagementPair(ctx context.Context, in protocol.ManagementPairRequest) (protocol.ManagementIdentity, error) {
	c, err := verifiedManagementPeer(ctx)
	if err != nil {
		return protocol.ManagementIdentity{}, err
	}
	if len(c.Subject.OrganizationalUnit) != 1 || len(in.CSR) > 8192 {
		return protocol.ManagementIdentity{}, status.Error(codes.InvalidArgument, "endpoint certificate and bounded CSR required")
	}
	p, _ := pem.Decode(in.CSR)
	if p == nil || p.Type != "CERTIFICATE REQUEST" {
		return protocol.ManagementIdentity{}, status.Error(codes.InvalidArgument, "invalid CSR")
	}
	csr, err := x509.ParseCertificateRequest(p.Bytes)
	if err != nil || csr.CheckSignature() != nil {
		return protocol.ManagementIdentity{}, status.Error(codes.InvalidArgument, "invalid CSR signature")
	}
	if _, ok := csr.PublicKey.(ed25519.PublicKey); !ok {
		return protocol.ManagementIdentity{}, status.Error(codes.InvalidArgument, "Ed25519 key required")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	d, err := h.loadDevice(c.Subject.CommonName, c.Subject.OrganizationalUnit[0])
	if err != nil || !deviceCredentialMatches(d, c) {
		return protocol.ManagementIdentity{}, status.Error(codes.PermissionDenied, "current endpoint identity required")
	}
	g, err := h.loadManagementGrant(d.ID, d.Route)
	if err != nil {
		return protocol.ManagementIdentity{}, err
	}
	if publicKeyDigest(csr.RawSubjectPublicKeyInfo) == d.PublicKeySHA256 {
		return protocol.ManagementIdentity{}, status.Error(codes.InvalidArgument, "independent management key required")
	}
	pairKey := protocol.Digest(g.ID + ":" + publicKeyDigest(csr.RawSubjectPublicKeyInfo))
	var rec managementRecord
	var b []byte
	err = h.db.QueryRow("SELECT data FROM management_identities WHERE pair_key=?", pairKey).Scan(&b)
	if err == nil {
		if err = json.Unmarshal(b, &rec); err != nil {
			return protocol.ManagementIdentity{}, err
		}
		if p, _ := pem.Decode(rec.Certificate); p != nil {
			if cert, e := x509.ParseCertificate(p.Bytes); e == nil && time.Until(cert.NotAfter) > 30*24*time.Hour {
				return protocol.ManagementIdentity{ID: rec.ID, Certificate: rec.Certificate}, nil
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return protocol.ManagementIdentity{}, err
	} else {
		rec = managementRecord{ID: ID(), GrantID: g.ID, DeviceID: d.ID, Route: d.Route, PublicKey: publicKeyDigest(csr.RawSubjectPublicKeyInfo)}
	}
	rec, err = h.issueManagement(rec, csr.PublicKey)
	if err != nil {
		return protocol.ManagementIdentity{}, err
	}
	b, _ = json.Marshal(rec)
	_, err = h.db.Exec("INSERT INTO management_identities(k,pair_key,data) VALUES(?,?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", rec.ID, pairKey, b)
	return protocol.ManagementIdentity{ID: rec.ID, Certificate: rec.Certificate}, err
}
func (h *Host) managementIdentity(c *x509.Certificate) (rec managementRecord, err error) {
	if c == nil || len(c.Subject.OrganizationalUnit) != 1 || c.Subject.OrganizationalUnit[0] != "management" || time.Now().Before(c.NotBefore) || !time.Now().Before(c.NotAfter) {
		return rec, errors.New("invalid management identity")
	}
	var b []byte
	if err = h.db.QueryRow("SELECT data FROM management_identities WHERE k=?", c.Subject.CommonName).Scan(&b); err != nil {
		return
	}
	if err = json.Unmarshal(b, &rec); err != nil {
		return
	}
	g, e := h.loadManagementGrant(rec.DeviceID, rec.Route)
	if e != nil || g.ID != rec.GrantID || c.Subject.SerialNumber != rec.GrantID || publicKeyDigest(c.RawSubjectPublicKeyInfo) != rec.PublicKey {
		return rec, errors.New("management grant revoked")
	}
	return rec, nil
}
func (h *Host) ManagementRenew(ctx context.Context) (protocol.ManagementIdentity, error) {
	c, err := verifiedManagementPeer(ctx)
	if err != nil {
		return protocol.ManagementIdentity{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	rec, err := h.managementIdentity(c)
	if err != nil {
		return protocol.ManagementIdentity{}, status.Error(codes.PermissionDenied, "MANAGEMENT_NOT_AUTHORIZED")
	}
	p, _ := pem.Decode(rec.Certificate)
	if p == nil {
		return protocol.ManagementIdentity{}, errors.New("invalid stored management certificate")
	}
	current, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		return protocol.ManagementIdentity{}, err
	}
	if time.Until(current.NotAfter) < 30*24*time.Hour {
		rec, err = h.issueManagement(rec, c.PublicKey)
		if err != nil {
			return protocol.ManagementIdentity{}, err
		}
		b, _ := json.Marshal(rec)
		if _, err = h.db.Exec("UPDATE management_identities SET data=? WHERE k=?", b, rec.ID); err != nil {
			return protocol.ManagementIdentity{}, err
		}
	}
	return protocol.ManagementIdentity{ID: rec.ID, Certificate: rec.Certificate}, nil
}

// BoundedWriter keeps API responses bounded without retaining oversized output.
type managementWriter struct {
	header   http.Header
	body     bytes.Buffer
	code     int
	overflow bool
}

func (w *managementWriter) Header() http.Header { return w.header }
func (w *managementWriter) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *managementWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = 200
	}
	if w.body.Len()+len(b) > protocol.ManagementBodyBytes {
		w.overflow = true
		return 0, errors.New("management response too large")
	}
	return w.body.Write(b)
}
func (h *Host) ManagementCall(ctx context.Context, in protocol.ManagementRequest) (protocol.ManagementResponse, error) {
	c, err := verifiedManagementPeer(ctx)
	if err != nil {
		return protocol.ManagementResponse{}, err
	}
	u, err := url.ParseRequestURI(in.Path)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(in.Path, "/v1/") || strings.Contains(in.Path, "\\") || len(in.Path) > 8192 || len(in.Body) > protocol.ManagementBodyBytes {
		return protocol.ManagementResponse{}, status.Error(codes.InvalidArgument, "invalid API request")
	}
	if in.Method != "GET" && in.Method != "POST" && in.Method != "PUT" && in.Method != "DELETE" {
		return protocol.ManagementResponse{}, status.Error(codes.InvalidArgument, "invalid API method")
	}
	r, err := http.NewRequestWithContext(context.WithValue(ctx, managementPrincipal{}, c), in.Method, "https://127.0.0.1"+in.Path, bytes.NewReader(in.Body))
	if err != nil {
		return protocol.ManagementResponse{}, err
	}
	r.Header.Set("Content-Type", "application/json")
	w := &managementWriter{header: make(http.Header)}
	h.handler().ServeHTTP(w, r)
	if w.overflow {
		return protocol.ManagementResponse{}, status.Error(codes.ResourceExhausted, "API response exceeds existing 2 MiB body limit; page the results")
	}
	if w.code == 0 {
		w.code = 200
	}
	return protocol.ManagementResponse{Status: w.code, ContentType: w.header.Get("Content-Type"), Body: w.body.Bytes()}, nil
}
