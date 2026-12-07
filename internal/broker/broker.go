package broker

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/peer"
	_ "modernc.org/sqlite"
)

type Config struct {
	StateDir     string   `json:"state_dir"`
	Listen       string   `json:"listen"`
	API          string   `json:"api"`
	ServerName   string   `json:"server_name"`
	AllowedCIDRs []string `json:"allowed_cidrs"`
	// RetentionHours bounds terminal job records. Zero selects the default
	// of 720 hours (30 days). Non-terminal jobs are never swept.
	RetentionHours int `json:"retention_hours,omitempty"`
	// SessionIdleSeconds bounds how long a terminal relay may go without a
	// poll before the broker reaps it. Zero selects the default of 1800
	// seconds (30 minutes). It is expressed in seconds rather than minutes
	// because the rehearsal window has to be able to shrink the bound without
	// waiting half an hour; shortening it in production abandons shells on the
	// endpoint sooner, which is why the default is the documented value.
	SessionIdleSeconds int `json:"session_idle_seconds,omitempty"`
	// RetentionSweepSeconds is the interval between retention sweeps after the
	// one performed at startup. Zero selects the default of 21600 seconds (six
	// hours), which is what the operator guidance promises. It exists so the
	// repeat can be rehearsed: a six-hour timer cannot be observed by any test,
	// and a silent goroutine is indistinguishable from one that never ran.
	RetentionSweepSeconds int `json:"retention_sweep_seconds,omitempty"`
	// BrokerID is the persistent per-installation identity announced in every
	// welcome. Endpoints remember it: the same CA answering with a different
	// BrokerID is refused (split-brain fencing) unless the endpoint opts in.
	BrokerID string `json:"broker_id,omitempty"`
	// LegacyDeviceCertificates explicitly selects public device certificates
	// whose keys may migrate an existing unbound record. Never trust first use.
	LegacyDeviceCertificates []string `json:"legacy_device_certificates,omitempty"`
}
type ClientConfig struct {
	URL       string `json:"url"`
	CAFile    string `json:"ca_file"`
	TokenFile string `json:"token_file"`
}
type EnrollmentSpec struct {
	Name         string   `json:"name"`
	Route        string   `json:"route"`
	Profile      string   `json:"profile"`
	Capabilities []string `json:"capabilities"`
	DeviceID     string   `json:"device_id,omitempty"`
}
type Ticket struct {
	Spec    EnrollmentSpec             `json:"spec"`
	Expires time.Time                  `json:"expires"`
	CSRHash string                     `json:"csr_hash,omitempty"`
	Result  *protocol.EnrollmentResult `json:"result,omitempty"`
}
type connection struct {
	maintenance  bool
	lastReceived time.Time
	epoch        string
	started      time.Time
	device       protocol.Device
	out          chan protocol.Message
	stop         chan struct{}
	ready        bool
}

const endpointSilenceLimit = 90 * time.Second

func (c *connection) fresh(now time.Time) bool {
	return c != nil && !c.lastReceived.IsZero() && now.Sub(c.lastReceived) <= endpointSilenceLimit
}
func (c *connection) online(now time.Time) bool { return c.fresh(now) && c.ready && !c.maintenance }

type Host struct {
	// OnReady, when set, is called once both listeners are bound and
	// serving (#153). It is deliberately a field rather than a Serve
	// parameter so existing callers are unaffected.
	OnReady func()

	cfg      Config
	db       *sql.DB
	ca       *x509.Certificate
	key      ed25519.PrivateKey
	token    string
	mu       sync.Mutex
	conns    map[string]*connection
	updaters map[string]*supervisorConnection
	// transferOffsets holds acknowledged chunk offsets not yet flushed to
	// SQLite; a broker restart resumes from the last persisted offset and
	// endpoint idempotency covers the replayed window.
	transferOffsets map[string]int64
	// sessions holds live terminal relays; entries exist only while the
	// device stream and an actively polling client do.
	sessions         map[string]*brokerSession
	updateLease      string
	updateLeaseUntil time.Time
	stateLock        *os.File
}

func ID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func SaveJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return os.WriteFile(path, b, 0600)
}
func WritePEM(path, typ string, b []byte) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}), 0600)
}
func Init(c Config, clientPath string) error {
	if c.StateDir == "" || c.ServerName == "" {
		return errors.New("state_dir and server_name required")
	}
	storage, e := prepareInitialization(c, clientPath)
	if e != nil {
		return e
	}
	defer storage.Close()
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(ID())), Subject: pkix.Name{CommonName: "Tendril private CA"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(5, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	cert, e := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, pub, key)
	if e != nil {
		return e
	}
	ca, e := x509.ParseCertificate(cert)
	if e != nil {
		return e
	}
	der, e := x509.MarshalPKCS8PrivateKey(key)
	if e != nil {
		return e
	}
	if e = storage.writePEM(filepath.Join(c.StateDir, "ca.key"), "PRIVATE KEY", der); e != nil {
		return e
	}
	if e = storage.writePEM(filepath.Join(c.StateDir, "ca.pem"), "CERTIFICATE", cert); e != nil {
		return e
	}
	spub, skey, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	s := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(ID())), Subject: pkix.Name{CommonName: c.ServerName}, DNSNames: []string{c.ServerName, "localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, e = x509.CreateCertificate(rand.Reader, s, ca, spub, key)
	if e != nil {
		return e
	}
	der, e = x509.MarshalPKCS8PrivateKey(skey)
	if e != nil {
		return e
	}
	if e = storage.writePEM(filepath.Join(c.StateDir, "server.key"), "PRIVATE KEY", der); e != nil {
		return e
	}
	if e = storage.writePEM(filepath.Join(c.StateDir, "server.pem"), "CERTIFICATE", cert); e != nil {
		return e
	}
	token := ID() + ID()
	if e = storage.writeFile(filepath.Join(c.StateDir, "client.token"), []byte(token)); e != nil {
		return e
	}
	if c.BrokerID == "" {
		c.BrokerID = ID()
	}
	if e = storage.writeJSON(filepath.Join(c.StateDir, "host.json"), c); e != nil {
		return e
	}
	return storage.writeJSON(clientPath, ClientConfig{URL: "https://" + c.API, CAFile: filepath.Join(c.StateDir, "ca.pem"), TokenFile: filepath.Join(c.StateDir, "client.token")})
}
func Open(c Config) (*Host, error) {
	cb, e := os.ReadFile(filepath.Join(c.StateDir, "ca.pem"))
	if e != nil {
		return nil, e
	}
	p, _ := pem.Decode(cb)
	if p == nil {
		return nil, errors.New("invalid CA")
	}
	ca, e := x509.ParseCertificate(p.Bytes)
	if e != nil {
		return nil, e
	}
	kb, e := os.ReadFile(filepath.Join(c.StateDir, "ca.key"))
	if e != nil {
		return nil, e
	}
	p, _ = pem.Decode(kb)
	if p == nil {
		return nil, errors.New("invalid CA key")
	}
	k, e := x509.ParsePKCS8PrivateKey(p.Bytes)
	if e != nil {
		return nil, e
	}
	key, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("invalid key type")
	}
	token, e := os.ReadFile(filepath.Join(c.StateDir, "client.token"))
	if e != nil {
		return nil, e
	}
	db, e := sql.Open("sqlite", filepath.Join(c.StateDir, "host.db"))
	if e != nil {
		return nil, e
	}
	if c.BrokerID == "" {
		// Pre-fencing installations self-heal: persist a fresh identity so
		// endpoints can start remembering it.
		c.BrokerID = ID()
		if b, e2 := json.MarshalIndent(c, "", "  "); e2 == nil {
			if e2 = os.WriteFile(filepath.Join(c.StateDir, "host.json"), b, 0600); e2 != nil {
				log.Printf("broker identity self-heal write failed: %v", e2)
			}
		}
	}
	stateLock, e := lockStateDir(c.StateDir)
	if e != nil {
		return nil, fmt.Errorf("another Tendril broker owns %s: %w", c.StateDir, e)
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000; CREATE TABLE IF NOT EXISTS devices (k TEXT PRIMARY KEY, data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS tickets(k TEXT PRIMARY KEY,data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS jobs(k TEXT PRIMARY KEY,request_id TEXT UNIQUE NOT NULL,digest TEXT NOT NULL,data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS transfers (k TEXT PRIMARY KEY, request_id TEXT UNIQUE NOT NULL, digest TEXT NOT NULL, data BLOB NOT NULL, offset INTEGER NOT NULL DEFAULT 0);`)
	if e != nil {
		return nil, e
	}
	if _, e = db.Exec(`CREATE INDEX IF NOT EXISTS transfers_state_idx ON transfers(json_extract(data,'$.state')); CREATE INDEX IF NOT EXISTS transfers_created_idx ON transfers(json_extract(data,'$.created') DESC, k DESC); CREATE INDEX IF NOT EXISTS transfers_expiry_idx ON transfers(julianday(json_extract(data,'$.expires'))); CREATE INDEX IF NOT EXISTS transfers_live_idx ON transfers(k) WHERE json_extract(data,'$.state') NOT IN ('succeeded','aborted','expired');`); e != nil {
		return nil, e
	}
	if _, e = db.Exec("CREATE TABLE IF NOT EXISTS job_aliases(k TEXT PRIMARY KEY,job_id TEXT NOT NULL)"); e != nil {
		return nil, e
	}
	if _, e = db.Exec(receiptSchema); e != nil {
		return nil, e
	}
	if _, e = db.Exec(managementSchema); e != nil {
		return nil, e
	}
	// SQLite opens host.db (and WAL sidecars) with its own file modes; the
	// state directory is owner-only, but tighten the job/registry files
	// themselves so their contents do not rely on the directory alone.
	privateProtectSQLiteFiles(filepath.Join(c.StateDir, "host.db"))
	h := &Host{cfg: c, db: db, ca: ca, key: key, token: strings.TrimSpace(string(token)), conns: map[string]*connection{}, transferOffsets: map[string]int64{}, sessions: map[string]*brokerSession{}, stateLock: stateLock}
	if e = h.migrateLegacyCredentials(); e != nil {
		h.Close()
		return nil, e
	}
	return h, nil
}

// Close releases the state lock and database. Process exit also releases the
// OS lock without an explicit call.
func (h *Host) Close() error {
	if h.stateLock != nil {
		h.stateLock.Close()
	}
	return h.db.Close()
}
func deviceKey(id, route string) string { return id + "/" + route }
func (h *Host) loadDevice(id, route string) (protocol.Device, error) {
	var b []byte
	var d protocol.Device
	e := h.db.QueryRow("SELECT data FROM devices WHERE k=?", deviceKey(id, route)).Scan(&b)
	if e == nil {
		e = json.Unmarshal(b, &d)
	}
	return d, e
}
func (h *Host) saveDevice(d protocol.Device) error {
	b, e := json.Marshal(d)
	if e != nil {
		return e
	}
	_, e = h.db.Exec("INSERT INTO devices(k,data) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", deviceKey(d.ID, d.Route), b)
	return e
}
func (h *Host) loadJob(id string) (protocol.Job, error) {
	var b []byte
	var j protocol.Job
	e := h.db.QueryRow("SELECT data FROM job_history WHERE k=?", id).Scan(&b)
	if errors.Is(e, sql.ErrNoRows) {
		e = h.db.QueryRow("SELECT job_history.data FROM job_aliases JOIN job_history ON job_history.k=job_aliases.job_id WHERE job_aliases.k=?", id).Scan(&b)
	}
	if e == nil {
		e = json.Unmarshal(b, &j)
	}
	return j, e
}
func (h *Host) saveJob(j protocol.Job) error {
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	_, e = h.db.Exec("INSERT INTO jobs(k,request_id,digest,data) VALUES(?,?,?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", j.ID, j.Request.RequestID, j.Digest, b)
	return e
}
func (h *Host) allJobs() ([]protocol.Job, error) {
	rows, e := h.db.Query("SELECT data FROM jobs")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []protocol.Job{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var j protocol.Job
		if e = json.Unmarshal(b, &j); e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (h *Host) Enroll(ctx context.Context, e protocol.Enrollment) (protocol.EnrollmentResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var t Ticket
	var b []byte
	if len(e.Token) > 256 || len(e.CSR) > 8192 {
		return protocol.EnrollmentResult{}, errors.New("invalid enrollment")
	}
	if err := h.db.QueryRow("SELECT data FROM tickets WHERE k=?", protocol.Digest(e.Token)).Scan(&b); err != nil {
		return protocol.EnrollmentResult{}, errors.New("enrollment denied")
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return protocol.EnrollmentResult{}, err
	}
	hash := protocol.Digest(e.CSR)
	if t.Result != nil {
		if t.CSRHash == hash {
			return *t.Result, nil
		}
		return protocol.EnrollmentResult{}, errors.New("enrollment already used")
	}
	if time.Now().After(t.Expires) {
		return protocol.EnrollmentResult{}, errors.New("enrollment expired")
	}
	p, _ := pem.Decode(e.CSR)
	der := e.CSR
	if p != nil {
		der = p.Bytes
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return protocol.EnrollmentResult{}, errors.New("invalid CSR")
	}
	if err = csr.CheckSignature(); err != nil {
		return protocol.EnrollmentResult{}, errors.New("invalid CSR signature")
	}
	if _, ok := csr.PublicKey.(ed25519.PublicKey); !ok {
		return protocol.EnrollmentResult{}, errors.New("Ed25519 device key required")
	}
	d := protocol.Device{ID: t.Spec.DeviceID, Name: t.Spec.Name, Route: t.Spec.Route, Profile: t.Spec.Profile, Capabilities: t.Spec.Capabilities, CredentialID: ID(), PublicKeySHA256: publicKeyDigest(csr.RawSubjectPublicKeyInfo)}
	if d.ID == "" {
		d.ID = ID()
	}
	now := time.Now()
	notAfter := now.AddDate(0, 3, 0)
	d.CertNotAfter = notAfter.UTC()
	c := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(ID())), Subject: pkix.Name{CommonName: d.ID, OrganizationalUnit: []string{d.Route}, SerialNumber: d.CredentialID}, NotBefore: now.Add(-5 * time.Minute), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, c, h.ca, csr.PublicKey, h.key)
	if err != nil {
		return protocol.EnrollmentResult{}, err
	}
	result := protocol.EnrollmentResult{Device: d, Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})}
	t.CSRHash = hash
	t.Result = &result
	b, _ = json.Marshal(t)
	db, _ := json.Marshal(d)
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Enrollment of a known logical device is an explicit re-admission:
	// the fresh spec replaces the record (capabilities, expiry), revocation
	// is cleared, and durable job history keyed by request ID is untouched.
	if _, err = tx.Exec("INSERT INTO devices(k,data) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", deviceKey(d.ID, d.Route), db); err != nil {
		return result, err
	}
	if _, err = tx.Exec("UPDATE tickets SET data=? WHERE k=?", b, protocol.Digest(e.Token)); err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	// A previous credential cannot keep using an already authenticated stream.
	if old := h.conns[deviceKey(d.ID, d.Route)]; old != nil {
		close(old.stop)
		delete(h.conns, deviceKey(d.ID, d.Route))
		h.closeDeviceSessions(deviceKey(d.ID, d.Route))
	}
	return result, nil
}
func (h *Host) Connect(s grpc.ServerStream) error {
	p, ok := peer.FromContext(s.Context())
	if !ok {
		return errors.New("client identity required")
	}
	ti, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || len(ti.State.VerifiedChains) == 0 {
		return errors.New("mTLS required")
	}
	cert := ti.State.PeerCertificates[0]
	if len(cert.Subject.OrganizationalUnit) != 1 {
		return errors.New("route certificate required")
	}
	m, e := protocol.Recv(s)
	if e != nil {
		return e
	}
	if m.Kind == "supervisor-hello" || m.Kind == "installation-hello" {
		return h.connectSupervisor(s, cert, m)
	}
	if m.Kind == "installation-feed" {
		return h.serveInstallationFeed(s, cert, m)
	}
	if m.Kind != "hello" || m.Version != protocol.Version || m.Device == nil {
		return errors.New("invalid hello")
	}
	h.mu.Lock()
	d, e := h.loadDevice(cert.Subject.CommonName, cert.Subject.OrganizationalUnit[0])
	if e != nil || !deviceCredentialMatches(d, cert) || m.Device.ID != d.ID || m.Device.Route != d.Route || m.Device.Profile != d.Profile {
		h.mu.Unlock()
		return errors.New("device denied")
	}
	d.Identity = m.Device.Identity
	d.Build = m.Device.Build
	d.Updater = protocol.SafeUpdaterStatus(m.Device.Updater)
	d.Notification = protocol.SafeNotificationStatus(m.Device.Notification)
	if d.Notification != nil {
		d.Notification.Updated = time.Now().UTC()
	}
	d.Version = m.Device.Version
	d.LastSeen = time.Now().UTC()
	d.Online = false
	if e = h.saveDevice(d); e != nil {
		h.mu.Unlock()
		return e
	}
	key := deviceKey(d.ID, d.Route)
	c := &connection{epoch: ID(), started: time.Now().UTC(), lastReceived: d.LastSeen, device: d, out: make(chan protocol.Message, 64), stop: make(chan struct{})}
	c.maintenance = h.supervisorPending(key)
	if old := h.conns[key]; old != nil {
		close(old.stop)
		h.closeDeviceSessions(key)
	}
	h.conns[key] = c
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.conns[key] == c {
			delete(h.conns, key)
			// Disconnect detection is not endpoint traffic. Preserve its last
			// verified inbound observation, even after a silent/stalled stream.
			if d, e := h.loadDevice(c.device.ID, c.device.Route); e == nil {
				d.LastSeen = c.lastReceived
				d.Online = false
				_ = h.saveDevice(d)
			}
			h.closeDeviceSessions(key)
		}
		h.mu.Unlock()
	}()
	if e = protocol.Send(s, protocol.Message{Kind: "welcome", Epoch: c.epoch, BrokerID: h.cfg.BrokerID, JournalReceipts: true}); e != nil {
		return e
	}
	received := make(chan protocol.Message)
	errs := make(chan error, 1)
	go func() {
		for {
			m, e := protocol.Recv(s)
			if e != nil {
				select {
				case errs <- e:
				default:
				}
				return
			}
			select {
			case received <- m:
			case <-s.Context().Done():
				return
			case <-c.stop:
				return
			}
		}
	}()
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.Context().Done():
			return s.Context().Err()
		case <-c.stop:
			return errors.New("stream replaced or revoked")
		case e := <-errs:
			return e
		case out := <-c.out:
			h.mu.Lock()
			active := h.conns[key] == c
			current, authErr := h.loadDevice(c.device.ID, c.device.Route)
			if authErr != nil || !deviceCredentialMatches(current, cert) {
				active = false
			}
			if out.Kind == "job" && out.Job != nil && (out.Job.Request.Profile != current.Profile || !protocol.CapabilityAllowed(current.Capabilities, out.Job.Request.Operation)) {
				active = false
			}
			if strings.HasPrefix(out.Kind, "transfer-") && out.Transfer != nil && (out.Transfer.Profile != current.Profile || !protocol.CapabilityAllowed(current.Capabilities, "transfer")) {
				active = false
			}
			if !active {
				h.mu.Unlock()
				return errors.New("stream authorization changed")
			}
			if out.Kind == "job" && out.Job != nil {
				if c.maintenance || out.Job.Supervisor {
					h.mu.Unlock()
					continue
				}
				j, loadErr := h.loadJob(out.Job.ID)
				if loadErr != nil {
					h.mu.Unlock()
					return loadErr
				}
				if protocol.Terminal(j.State) || j.DispatchState == "recovered" {
					h.mu.Unlock()
					continue
				}
				if j.DispatchState != "issued" {
					j.DispatchState = "issued"
					if e = h.saveJob(j); e != nil {
						h.mu.Unlock()
						return e
					}
				}
				out.Job = &j
			}
			out.Epoch = c.epoch
			h.mu.Unlock()
			// Authorization is linearized above. Revocation cannot recall work
			// already issued; never hold the global registry lock during network IO.
			e = protocol.Send(s, out)
			if e != nil {
				return e
			}
		case m := <-received:
			if m.Version != protocol.Version {
				return errors.New("version mismatch")
			}
			if m.Epoch != c.epoch {
				return errors.New("stale connection epoch")
			}
			h.mu.Lock()
			current, authErr := h.loadDevice(c.device.ID, c.device.Route)
			if h.conns[key] != c || authErr != nil || !deviceCredentialMatches(current, cert) {
				h.mu.Unlock()
				return errors.New("stale stream")
			}
			e = nil
			if m.Kind == "ready" {
				c.ready = true
				current.LastSeen = time.Now().UTC()
				e = h.saveDevice(current)
				if e == nil {
					e = h.dispatch(c)
				}
			} else if m.Kind == "updater-status" && m.Device != nil {
				current.Notification = protocol.SafeNotificationStatus(m.Device.Notification)
				if current.Notification != nil {
					current.Notification.Updated = time.Now().UTC()
				}
				current.Updater = protocol.SafeUpdaterStatus(m.Device.Updater)
				if current.Updater != nil {
					current.Updater.Updated = time.Now().UTC()
				}
				e = h.saveDevice(current)
			} else if m.Kind == "record" && m.Job != nil {
				e = h.record(c, *m.Job)
			} else if m.Kind == "transfer-ack" && m.Transfer != nil {
				routeTransferAck(m)
			} else if m.Kind == "session" && m.Session != nil {
				e = h.routeSession(key, m)
			} else if m.Kind == "renew" {
				e = h.renewStream(c, cert)
			} else if m.Kind != "heartbeat" {
				e = errors.New("invalid endpoint record")
			}
			if e == nil {
				c.lastReceived = time.Now().UTC()
				if c.lastReceived.Sub(current.LastSeen) >= 30*time.Second {
					current.LastSeen = c.lastReceived
					e = h.saveDevice(current)
				}
			}
			h.mu.Unlock()
			if e != nil {
				return e
			}
		case <-tick.C:
			h.mu.Lock()
			if !c.fresh(time.Now().UTC()) {
				e = errors.New("endpoint traffic timed out")
			} else if h.conns[key] == c && c.ready {
				e = h.dispatch(c)
			}
			h.mu.Unlock()
			if e != nil {
				return e
			}
		}
	}
}

// renewStream reissues the device certificate on the endpoint's request,
// over the endpoint's own authenticated mTLS stream: identity comes from
// the verified peer certificate (same CN/OU, same public key), not from
// frame content. Revocation is checked against the live store. The
// endpoint swaps the new chain into its keypair files; it takes effect
// on the next dial, never mid-stream.
func (h *Host) renewStream(c *connection, peer *x509.Certificate) error {
	d, e := h.loadDevice(c.device.ID, c.device.Route)
	if e != nil || !deviceCredentialMatches(d, peer) {
		return errors.New("device denied")
	}
	now := time.Now().UTC()
	notAfter := now.AddDate(0, 3, 0)
	tmpl := &x509.Certificate{SerialNumber: new(big.Int).SetBytes([]byte(ID())), Subject: pkix.Name{CommonName: d.ID, OrganizationalUnit: []string{d.Route}, SerialNumber: d.CredentialID}, NotBefore: now.Add(-5 * time.Minute), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tmpl, h.ca, peer.PublicKey, h.key)
	if e != nil {
		return e
	}
	d.CertNotAfter = notAfter
	if e = h.saveDevice(d); e != nil {
		return e
	}
	select {
	case c.out <- protocol.Message{Kind: "cert", CertPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))}:
	default:
		return errors.New("slow endpoint")
	}
	return nil
}
func (h *Host) record(c *connection, in protocol.Job) error {
	if in.Supervisor || in.InstallationUpdate || h.supervisorJob(in.ID) {
		return errors.New("supervisor receipt requires supervisor stream")
	}
	if e := protocol.ValidateRecord(in); e != nil {
		return e
	}
	old, e := h.loadJob(in.ID)
	if e != nil {
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// An authenticated endpoint may recover retained history, never new
		// executable work. Nonterminal observations are quarantined explicitly.
		if in.ID == "" || len(in.ID) > 128 || in.Request.Validate() != nil || in.Request.DeviceID != c.device.ID || in.Request.Route != c.device.Route || protocol.Digest(in.Request) != in.Digest {
			return errors.New("unknown job")
		}
		if e = h.persistRecoveredJob(recoveredRecord(in)); e != nil {
			return e
		}
		select {
		case c.out <- protocol.Message{Kind: "ack", JobID: in.ID, Seq: in.Seq}:
		default:
			return errors.New("slow endpoint")
		}
		return nil
	}
	if old.ID != in.ID || old.Request.DeviceID != c.device.ID || old.Request.Route != c.device.Route || old.Digest != in.Digest || protocol.Digest(in.Request) != old.Digest {
		return errors.New("job binding mismatch")
	}
	if len(in.Result.Stdout)+len(in.Result.Stderr) > 2*protocol.MaxOutput || len(in.Result.Content) > protocol.MaxContent {
		return errors.New("output limit")
	}
	in.RecoveryPending = false
	if old.DispatchState == "recovered" {
		in = recoveredRecord(in)
	}
	if old.HistoryPruned {
		if e = h.validateReceiptReplay(old, in); e != nil {
			return e
		}
	} else if in.Seq == old.Seq && (recordDigest(in) != recordDigest(old) || (in.HistoryPruned && protocol.Digest(in.Result) != protocol.Digest(protocol.ResultReceipt(old).Result))) {
		return errors.New("conflicting replay for record sequence")
	}
	if in.HistoryPruned && in.Seq > old.Seq && protocol.Terminal(old.State) && !old.RecoveryPending {
		return errors.New("conflicting terminal receipt sequence")
	}
	if in.Seq > old.Seq && (!protocol.Terminal(old.State) || old.RecoveryPending) {
		in.CancellationRequested = old.CancellationRequested
		in.DispatchState = old.DispatchState
		in.Created = old.Created
		in.Expires = old.Expires
		if old.DispatchState == "recovered" || in.HistoryPruned {
			e = h.persistRecoveredJob(in)
		} else {
			e = h.saveJob(in)
		}
		if e != nil {
			return e
		}
	}
	select {
	case c.out <- protocol.Message{Kind: "ack", JobID: in.ID, Seq: in.Seq}:
	default:
		return errors.New("slow endpoint")
	}
	return nil
}
func (h *Host) dispatch(c *connection) error {
	if time.Now().Before(h.updateLeaseUntil) {
		return nil
	}
	if c.maintenance {
		return nil
	}
	d, err := h.loadDevice(c.device.ID, c.device.Route)
	if err != nil || d.Revoked {
		return errors.New("device grant revoked")
	}
	jobs, e := h.allJobs()
	if e != nil {
		return e
	}
	for _, j := range jobs {
		if j.Supervisor || j.Request.DeviceID != c.device.ID || j.Request.Route != c.device.Route || protocol.Terminal(j.State) || j.DispatchState == "recovered" {
			continue
		}
		if j.CancellationRequested {
			if j.State == "queued" {
				select {
				case c.out <- protocol.Message{Kind: "job", Job: &j}:
				default:
					return errors.New("backpressure")
				}
				continue
			}
			select {
			case c.out <- protocol.Message{Kind: "cancel", JobID: j.ID}:
			default:
				return errors.New("backpressure")
			}
			continue
		}
		if j.State != "queued" {
			continue
		}
		if (j.Request.Operation == "agent.update" || j.Request.Operation == "notification.send") && !c.started.IsZero() && j.Created.Before(c.started) {
			if err := h.settleUpdateJob(&j, time.Now().UTC(), true); err != nil {
				return err
			}
			continue
		}
		// A queued envelope may already have reached the endpoint. Only its
		// durable ledger can establish expiry without hiding an executed result.
		if j.Request.Profile != d.Profile || !protocol.CapabilityAllowed(d.Capabilities, j.Request.Operation) {
			continue
		}
		select {
		case c.out <- protocol.Message{Kind: "job", Job: &j}:
		default:
			return errors.New("backpressure")
		}
	}
	return nil
}

// settleUpdateJob does not infer whether an issued envelope ran. A later
// authenticated retained endpoint record may reconcile an unknown outcome.
// Caller holds h.mu.
func (h *Host) settleUpdateJob(j *protocol.Job, now time.Time, disconnected bool) error {
	if j.Supervisor {
		return nil
	}
	if (j.Request.Operation != "agent.update" && j.Request.Operation != "notification.send") || protocol.Terminal(j.State) || (!disconnected && now.Before(j.Expires)) {
		return nil
	}
	if j.DispatchState == "never" {
		j.State = "expired"
		j.Result.Error = "UPDATE_NOT_DISPATCHED"
		if j.Request.Operation == "notification.send" {
			j.Result.Error = "NOTIFICATION_NOT_DISPATCHED"
		}
	} else {
		j.State = "outcome_unknown"
		j.RecoveryPending = true
		j.Result.Error = "UPDATE_OUTCOME_UNKNOWN"
		if j.Request.Operation == "notification.send" {
			j.Result.Error = "NOTIFICATION_OUTCOME_UNKNOWN"
		}
	}
	j.Updated = now
	return h.saveJob(*j)
}
func (h *Host) settleExpiredUpdates(now time.Time) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	jobs, err := h.allJobs()
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if err = h.settleUpdateJob(&j, now, false); err != nil {
			return err
		}
	}
	return nil
}

// SweepRetention expires eligible settled evidence by age and compacts full
// results under pressure while retaining request receipts. Active and unknown
// effects never become disposable solely to meet a storage bound.
// retentionSweepInterval is the gap between retention sweeps after the startup
// one: the configured value when set, the six hours of the operator guidance
// otherwise. One method so the timer and anything that reports the schedule
// cannot disagree.
const defaultRetentionSweep = 6 * time.Hour

func (h *Host) retentionSweepInterval() time.Duration {
	if h.cfg.RetentionSweepSeconds > 0 {
		return time.Duration(h.cfg.RetentionSweepSeconds) * time.Second
	}
	return defaultRetentionSweep
}

// warnNonDefaultBounds announces any bound that a rehearsal left shortened.
// Both knobs shorten a real guarantee: a shorter relay bound abandons shells on
// the endpoint sooner, a shorter sweep interval re-reads the job table more
// often. Neither appears in any view an operator consults, so a value left in
// host.json after a rehearsal would change production behaviour in silence - the
// same silence the sweep logging above exists to break.
func (h *Host) warnNonDefaultBounds() {
	if b := h.sessionIdleBound(); b != defaultSessionIdleTimeout {
		log.Printf("broker: terminal relay idle bound is %s, not the default %s - idle sessions receive a close request", idlePhrase(b), idlePhrase(defaultSessionIdleTimeout))
	}
	if i := h.retentionSweepInterval(); i != defaultRetentionSweep {
		log.Printf("broker: retention sweep interval is %v, not the default %v - the job table is re-read more often than documented", i, defaultRetentionSweep)
	}
}

// reportSweep runs one sweep and says what it removed. A sweep that removes
// nothing stays silent, which is why the interval is observable rather than
// inferred from the log.
func (h *Host) reportSweep() {
	jd, td, e := h.SweepRetention()
	if e != nil {
		log.Printf("retention sweep failed: %v", e)
		return
	}
	if jd+td > 0 {
		log.Printf("retention swept jobs=%d expired-records=%d", jd, td)
	}
}

// retentionTickerLoop is the repeat the operator guidance promises ("at startup
// and every six hours"). It is a method rather than an anonymous goroutine in
// Serve so that the repeat can be exercised without binding listeners or waiting
// six hours: the startup sweep stays in Serve, where its ordering matters.
func (h *Host) retentionTickerLoop(ctx context.Context) {
	t := time.NewTicker(h.retentionSweepInterval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.reportSweep()
		}
	}
}

func (h *Host) SweepRetention() (int, int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	jd, e := h.sweepJobs(time.Now().UTC())
	if e != nil {
		return 0, 0, e
	}
	now := time.Now().UTC()
	td := 0
	rows, e := h.db.Query("SELECT k,data FROM tickets")
	if e != nil {
		return jd, 0, e
	}
	var stale []string
	for rows.Next() {
		var k string
		var b []byte
		if e = rows.Scan(&k, &b); e != nil {
			rows.Close()
			return jd, 0, e
		}
		var t Ticket
		if e = json.Unmarshal(b, &t); e == nil && now.Sub(t.Expires) > 24*time.Hour {
			stale = append(stale, k)
		}
	}
	if e = rows.Err(); e != nil {
		rows.Close()
		return jd, 0, e
	}
	rows.Close()
	for _, k := range stale {
		if _, e = h.db.Exec("DELETE FROM tickets WHERE k=?", k); e != nil {
			return jd, td, e
		}
		td++
	}
	// Expired transfers: drop the broker record and best-effort abort any
	// live endpoint staging so its disk is released too.
	var txRows *sql.Rows
	if txRows, e = h.db.Query("SELECT k,data FROM transfers WHERE json_extract(data,'$.state')<>'succeeded' AND julianday(json_extract(data,'$.expires')) < julianday(?)", now.Format(time.RFC3339Nano)); e != nil {
		return jd, td, e
	}
	var expiredTransfers []protocol.Transfer
	for txRows.Next() {
		var k string
		var b []byte
		if e = txRows.Scan(&k, &b); e != nil {
			continue
		}
		var t protocol.Transfer
		if e = json.Unmarshal(b, &t); e != nil || !now.After(t.Expires) {
			continue
		}
		t.ID = k
		expiredTransfers = append(expiredTransfers, t)
	}
	if e = txRows.Err(); e != nil {
		txRows.Close()
		return jd, td, e
	}
	if e = txRows.Close(); e != nil {
		return jd, td, e
	}
	// The query must release the sole database connection before any DELETE.
	for _, t := range expiredTransfers {
		tmu.Lock()
		busy := tgates[t.ID] != nil && tgates[t.ID].busy
		tmu.Unlock()
		if busy {
			continue // Do not race a finalization whose registry lock is released.
		}
		if _, e = h.db.Exec("DELETE FROM transfers WHERE k=?", t.ID); e != nil {
			return jd, td, e
		}
		delete(h.transferOffsets, t.ID)
		tmu.Lock()
		delete(tgates, t.ID)
		tmu.Unlock()
		td++
		if c := h.conns[deviceKey(t.DeviceID, t.Route)]; c != nil {
			select {
			case c.out <- protocol.Message{Kind: "transfer-abort", Transfer: &t}:
			default:
			}
		}
	}
	// Completed transfers have no live gate, offset or staging to cancel.
	// Delete them in the database without materializing a potentially huge
	// expired history into memory.
	tmu.Lock()
	var busyIDs []string
	for id, gate := range tgates {
		if gate.busy {
			busyIDs = append(busyIDs, id)
		}
	}
	tmu.Unlock()
	// Do not race an in-flight final/abort. Extremely unusual bursts can be
	// left for the next sweep instead of exceeding SQLite's parameter limit.
	if len(busyIDs) > 1000 {
		return jd, td, nil
	}
	query := "DELETE FROM transfers WHERE json_extract(data,'$.state')='succeeded' AND julianday(json_extract(data,'$.expires')) < julianday(?)"
	args := []any{now.Format(time.RFC3339Nano)}
	if len(busyIDs) > 0 {
		query += " AND k NOT IN (" + strings.TrimRight(strings.Repeat("?,", len(busyIDs)), ",") + ")"
		for _, id := range busyIDs {
			args = append(args, id)
		}
	}
	res, e := h.db.Exec(query, args...)
	if e != nil {
		return jd, td, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return jd, td, e
	}
	td += int(n)
	// Clean any legacy or interrupted cursor bookkeeping without scanning
	// completed history. Current successful finalization removes these eagerly.
	for id := range h.transferOffsets {
		var exists int
		if e = h.db.QueryRow("SELECT count(*) FROM transfers WHERE k=?", id).Scan(&exists); e != nil {
			return jd, td, e
		}
		if exists == 0 {
			delete(h.transferOffsets, id)
			tmu.Lock()
			delete(tgates, id)
			tmu.Unlock()
		}
	}
	return jd, td, nil
}

// deviceTLSConfig is the device-plane mTLS configuration. The TLS stack
// enforces certificate validity windows during the handshake, so an expired
// endpoint certificate cannot reconnect even before the revoked-store check
// in Connect runs. VerifyClientCertIfGiven still fully chains and times every
// presented certificate.
func deviceTLSConfig(tlsCert tls.Certificate, pool *x509.CertPool) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{tlsCert}, ClientCAs: pool, ClientAuth: tls.VerifyClientCertIfGiven, MinVersion: tls.VersionTLS13}
}

// Serve owns both listeners for its lifetime. Validation precedes binding;
// neither a partial bind nor a failed startup leaks a socket. OnReady is only
// called once both the private device and loopback client listeners are bound.
func (h *Host) Serve(ctx context.Context) error {
	host, port, e := net.SplitHostPort(h.cfg.Listen)
	if e != nil {
		return fmt.Errorf("device listener address: %w", e)
	}
	ips, e := net.LookupIP(host)
	if e != nil {
		return fmt.Errorf("device listener lookup: %w", e)
	}
	var bind net.IP
	for _, ip := range ips {
		if ip.To4() != nil && ip.IsPrivate() {
			bind = ip
			break
		}
	}
	if bind == nil {
		return errors.New("endpoint listener requires an explicit private IPv4 address")
	}
	apih, _, e := net.SplitHostPort(h.cfg.API)
	if e != nil || !net.ParseIP(apih).IsLoopback() {
		return errors.New("client API requires explicit loopback IP")
	}
	allowed := []*net.IPNet{}
	for _, v := range h.cfg.AllowedCIDRs {
		n, e := protocol.ParsePrivateCIDR(v)
		if e != nil {
			return e
		}
		allowed = append(allowed, n)
	}
	if len(allowed) == 0 {
		return errors.New("allowed_cidrs required")
	}
	tlsCert, e := tls.LoadX509KeyPair(filepath.Join(h.cfg.StateDir, "server.pem"), filepath.Join(h.cfg.StateDir, "server.key"))
	if e != nil {
		return e
	}
	pool := x509.NewCertPool()
	pool.AddCert(h.ca)
	tcp, e := listenDevice(ctx, net.JoinHostPort(bind.String(), port))
	if e != nil {
		return e
	}
	defer tcp.Close()
	apiListener, e := net.Listen("tcp", h.cfg.API)
	if e != nil {
		return fmt.Errorf("client API bind: %w", e)
	}
	defer apiListener.Close()
	if e := ctx.Err(); e != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	var background sync.WaitGroup
	defer func() { cancel(); background.Wait() }()
	start := func(f func()) { background.Add(1); go func() { defer background.Done(); f() }() }
	h.warnNonDefaultBounds()
	h.reportSweep()
	start(func() { h.retentionTickerLoop(ctx) })
	start(func() { h.sweepSessions(ctx) })
	start(func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if err := h.settleExpiredUpdates(now.UTC()); err != nil {
					log.Printf("update reconciliation failed: %v", err)
				}
			}
		}
	})
	gs := grpc.NewServer(grpc.Creds(credentials.NewTLS(deviceTLSConfig(tlsCert, pool))), grpc.MaxRecvMsgSize(protocol.ManagementMessageBytes), grpc.KeepaliveParams(keepalive.ServerParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}))
	protocol.Register(gs, h)
	protocol.RegisterManagement(gs, h)
	api := &http.Server{Addr: h.cfg.API, Handler: h.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{tlsCert}, MinVersion: tls.VersionTLS13}}
	defer gs.Stop()
	defer api.Close()
	errch := make(chan error, 2)
	go func() { errch <- gs.Serve(&privateListener{Listener: tcp, allowed: allowed}) }()
	go func() { errch <- api.ServeTLS(apiListener, "", "") }()
	if h.OnReady != nil {
		h.OnReady()
	}
	select {
	case <-ctx.Done():
		gs.Stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		api.Shutdown(shutdown)
		return nil
	case e := <-errch:
		if ctx.Err() != nil {
			return nil
		}
		return e
	}
}

type privateListener struct {
	net.Listener
	allowed []*net.IPNet
}

func (l *privateListener) Accept() (net.Conn, error) {
	for {
		c, e := l.Listener.Accept()
		if e != nil {
			return nil, e
		}
		host, _, e := net.SplitHostPort(c.RemoteAddr().String())
		ok := false
		if e == nil {
			for _, n := range l.allowed {
				if n.Contains(net.ParseIP(host)) {
					ok = true
					break
				}
			}
		}
		if ok {
			return c, nil
		}
		c.Close()
	}
}
func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, e error) {
	jsonReply(w, status, map[string]string{"error": e.Error()})
}
func decode(r *http.Request, v any) error {
	d := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return errors.New("extra request content")
	}
	return nil
}
func (h *Host) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		management, native := r.Context().Value(managementPrincipal{}).(*x509.Certificate)
		if r.Header.Get("Origin") != "" || (!native && subtle.ConstantTimeCompare([]byte(token), []byte(h.token)) != 1) {
			fail(w, 401, errors.New("unauthorized"))
			return
		}
		h.mu.Lock()
		// Check the grant at admission, under the same lock as the operation.
		// A previously established TLS channel is not a perpetual grant.
		if native {
			if _, err := h.managementIdentity(management); err != nil {
				h.mu.Unlock()
				fail(w, 403, errors.New("MANAGEMENT_NOT_AUTHORIZED"))
				return
			}
		}
		// Terminal output polls wait for bytes; they must not sit on the
		// global registry lock that device streams mutate under.
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/poll") {
			h.mu.Unlock()
			h.pollSession(w, r)
			return
		}
		defer h.mu.Unlock()
		if time.Now().Before(h.updateLeaseUntil) && (r.Method != "GET" || strings.HasSuffix(r.URL.Path, "/data")) && r.URL.Path != "/v1/controller-maintenance" {
			fail(w, 503, errors.New("CONTROLLER_RESTARTING"))
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/v1/management-grants":
			h.authorizeManagement(w, r)
		case r.Method == "POST" && r.URL.Path == "/v1/controller-maintenance":
			h.controllerMaintenance(w, r)
		case r.Method == "GET" && r.URL.Path == "/v1/sessions/capacity":
			jsonReply(w, 200, h.sessionCapacity())
		case r.Method == "GET" && r.URL.Path == "/v1/sessions":
			jsonReply(w, 200, map[string]any{"sessions": h.listSessions()})
		case r.Method == "POST" && r.URL.Path == "/v1/sessions":
			h.createSession(w, r)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/input"):
			h.sessionAction(w, r, "input")
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/resize"):
			h.sessionAction(w, r, "resize")
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/sessions/") && strings.HasSuffix(r.URL.Path, "/close"):
			h.sessionAction(w, r, "close")
		case r.Method == "GET" && r.URL.Path == "/v1/jobs":
			query, err := parseJobListQuery(r.URL.RawQuery)
			if err != nil {
				fail(w, 400, err)
				return
			}
			jobs, err := h.listJobs(r.Context(), query)
			if err != nil {
				fail(w, 500, err)
				return
			}
			jsonReply(w, 200, jobs)
		case r.Method == "GET" && r.URL.Path == "/v1/devices":
			rows, e := h.db.Query("SELECT data FROM devices")
			if e != nil {
				fail(w, 500, e)
				return
			}
			ds := []protocol.Device{}
			for rows.Next() {
				var b []byte
				rows.Scan(&b)
				var d protocol.Device
				json.Unmarshal(b, &d)
				c := h.conns[deviceKey(d.ID, d.Route)]
				d.Online = c.online(time.Now().UTC())
				d.Updater = h.observedUpdater(d)
				if c != nil {
					d.LastSeen = c.lastReceived
				}
				ds = append(ds, d)
			}
			rows.Close()
			jsonReply(w, 200, ds)
		case r.Method == "GET" && r.URL.Path == "/v1/build":
			jsonReply(w, 200, struct {
				Build buildinfo.Info `json:"build"`
				PID   int            `json:"pid"`
			}{buildinfo.Current(protocol.BuildVersion), os.Getpid()})
		case r.Method == "POST" && r.URL.Path == "/v1/enrollments":
			var s EnrollmentSpec
			if e := decode(r, &s); e != nil {
				fail(w, 400, e)
				return
			}
			// A new standard Termux enrollment gets the complete shell/files
			// preset. Explicit lists (including an empty list) remain authoritative;
			// re-enrollment must explicitly state its grants instead of defaulting.
			if s.DeviceID == "" && s.Route == "termux" && s.Profile == "termux-app" && s.Capabilities == nil {
				s.Capabilities = []string{"exec", "files.read", "files.write", "files.list", "files.stat", "transfer"}
			}
			if s.Name == "" || s.Route == "" || s.Profile == "" || len(s.Capabilities) == 0 {
				fail(w, 400, errors.New("enrollment scope required"))
				return
			}
			for _, c := range s.Capabilities {
				if !protocol.CapabilityAllowed([]string{"exec", "files.read", "files.stat", "files.list", "files.write", "transfer", "terminal", "installation.update"}, c) || (c == "installation.update" && (s.Route == "adb" || !protocol.CapabilityAllowed(s.Capabilities, "exec"))) {
					fail(w, 400, errors.New("unsupported capability"))
					return
				}
			}
			if s.DeviceID != "" {
				var n int
				if e := h.db.QueryRow("SELECT count(*) FROM devices WHERE json_extract(data,'$.device_id')=?", s.DeviceID).Scan(&n); e != nil || n == 0 {
					fail(w, 400, errors.New("existing logical device required"))
					return
				}
			}
			t := Ticket{Spec: s, Expires: time.Now().Add(15 * time.Minute)}
			token := ID() + ID()
			b, _ := json.Marshal(t)
			if _, e := h.db.Exec("INSERT INTO tickets(k,data) VALUES(?,?)", protocol.Digest(token), b); e != nil {
				fail(w, 500, e)
				return
			}
			jsonReply(w, 201, map[string]any{"token": token, "expires": t.Expires})
		case r.Method == "POST" && r.URL.Path == "/v1/installation-management":
			h.configureInstallation(w, r)
		case r.Method == "POST" && r.URL.Path == "/v1/jobs":
			var req protocol.Request
			if e := decode(r, &req); e != nil {
				fail(w, 400, e)
				return
			}
			if e := req.Validate(); e != nil {
				fail(w, 400, e)
				return
			}
			digest := protocol.Digest(req)
			var b []byte
			e := h.db.QueryRow("SELECT data FROM job_history WHERE request_id=?", req.RequestID).Scan(&b)
			if e == nil {
				var old protocol.Job
				if e = json.Unmarshal(b, &old); e != nil {
					fail(w, 500, e)
					return
				}
				if old.Digest != digest {
					fail(w, 409, errors.New("REQUEST_ID_CONFLICT"))
					return
				}
				jsonReply(w, 200, old)
				return
			}
			if e != sql.ErrNoRows {
				fail(w, 500, e)
				return
			}
			d, e := h.loadDevice(req.DeviceID, req.Route)
			if e != nil || d.Revoked || d.Profile != req.Profile || !protocol.CapabilityAllowed(d.Capabilities, req.Operation) {
				fail(w, 403, errors.New("PERMISSION_DENIED"))
				return
			}
			c := h.conns[deviceKey(d.ID, d.Route)]
			if req.Operation == "agent.update" && (protocol.CapabilityAllowed(d.Capabilities, "installation.update") || h.liveSupervisor(deviceKey(d.ID, d.Route)) != nil) {
				h.submitSupervisorUpdate(w, req, d)
				return
			}
			if req.Recover {
				fail(w, 409, errors.New("RECOVERY_SUPERVISOR_UNAVAILABLE"))
				return
			}
			if h.supervisorPending(deviceKey(d.ID, d.Route)) {
				fail(w, 409, errors.New("UPDATE_REQUEST_PENDING"))
				return
			}
			offline := !c.online(time.Now().UTC())
			if offline && !req.QueueIfOffline {
				fail(w, 409, errors.New("DEVICE_OFFLINE"))
				return
			}
			if req.Operation == "notification.send" {
				n := protocol.SafeNotificationStatus(d.Notification)
				if d.Route == "adb" || n == nil || !n.Available || n.SessionID != req.NotificationSession || time.Since(n.Updated) < 0 || time.Since(n.Updated) > 20*time.Second {
					fail(w, 409, errors.New("NOTIFICATION_UNAVAILABLE_OR_SESSION_CHANGED"))
					return
				}
			}
			if req.Operation == "agent.update" && (d.Route == "adb" || d.Updater == nil || !d.Updater.Available || time.Since(d.Updater.Updated) < 0 || time.Since(d.Updater.Updated) > 20*time.Second) {
				fail(w, 409, errors.New("UPDATER_UNAVAILABLE"))
				return
			}
			if req.Operation == "agent.update" {
				jobs, jobErr := h.allJobs()
				if jobErr != nil {
					fail(w, 500, jobErr)
					return
				}
				for _, prior := range jobs {
					if prior.Request.Operation == "agent.update" && prior.Request.DeviceID == d.ID && prior.Request.Route == d.Route && time.Now().Before(prior.Expires) && (!protocol.Terminal(prior.State) || (prior.State == "succeeded" && d.Updater.AttemptID != prior.ID)) {
						fail(w, 409, errors.New("UPDATE_REQUEST_PENDING"))
						return
					}
				}
			}
			now := time.Now().UTC()
			ttl := 2 * time.Minute
			if req.Operation == "agent.update" || req.Operation == "notification.send" {
				ttl = 30 * time.Second
			}
			if req.QueueIfOffline && req.QueueTTLMS > 0 {
				ttl = time.Duration(req.QueueTTLMS) * time.Millisecond
			}
			j := protocol.Job{ID: ID(), Request: req, Digest: digest, State: "queued", DispatchState: "never", Created: now, Updated: now, Expires: now.Add(ttl)}
			if e = h.admitJob(j); e != nil {
				status := 500
				var capacity *capacityError
				if errors.As(e, &capacity) {
					status = 409
				}
				fail(w, status, e)
				return
			}
			if !offline {
				select {
				case c.out <- protocol.Message{Kind: "job", Job: &j}:
				default:
				}
			}
			jsonReply(w, 202, j)
		case r.Method == "GET" && r.URL.Path == "/v1/jobs/capacity":
			capacity, e := h.jobCapacity()
			if e != nil {
				fail(w, 500, e)
				return
			}
			jsonReply(w, 200, capacity)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/jobs/"):
			j, e := h.loadJob(strings.TrimPrefix(r.URL.Path, "/v1/jobs/"))
			if e != nil {
				fail(w, 404, errors.New("job not found"))
				return
			}
			jsonReply(w, 200, j)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/cancel") && strings.HasPrefix(r.URL.Path, "/v1/jobs/"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/jobs/"), "/cancel")
			j, e := h.loadJob(id)
			if e != nil {
				// Same mapped refusal as the GET path: an unknown job id is
				// "job not found", never the raw storage driver error.
				fail(w, 404, errors.New("job not found"))
				return
			}
			if !protocol.Terminal(j.State) {
				j.CancellationRequested = true
				j.Updated = time.Now().UTC()
				if e = h.saveJob(j); e != nil {
					fail(w, 500, e)
					return
				}
				if c := h.conns[deviceKey(j.Request.DeviceID, j.Request.Route)]; c != nil {
					if j.State == "queued" {
						select {
						case c.out <- protocol.Message{Kind: "job", Job: &j}:
						default:
						}
					}
					select {
					case c.out <- protocol.Message{Kind: "cancel", JobID: j.ID}:
					default:
					}
				}
			}
			jsonReply(w, 200, j)
		case r.Method == "POST" && r.URL.Path == "/v1/revoke":
			var target struct {
				DeviceID string `json:"device_id"`
				Route    string `json:"route"`
			}
			if e := decode(r, &target); e != nil {
				fail(w, 400, e)
				return
			}
			d, e := h.loadDevice(target.DeviceID, target.Route)
			if e != nil {
				fail(w, 404, e)
				return
			}
			d.Revoked = true
			if e = h.saveDevice(d); e != nil {
				fail(w, 500, e)
				return
			}
			if c := h.conns[deviceKey(d.ID, d.Route)]; c != nil {
				close(c.stop)
				delete(h.conns, deviceKey(d.ID, d.Route))
			}
			// Reconcile non-terminal jobs the revoked identity can no longer
			// report: queued work never dispatched becomes cancelled; work
			// already dispatched or running ends outcome_unknown because the
			// broker cannot observe its result. The OS process on the device
			// is not stopped by revocation.
			if js, e2 := h.allJobs(); e2 == nil {
				for _, j := range js {
					if j.Request.DeviceID != d.ID || j.Request.Route != d.Route || protocol.Terminal(j.State) {
						continue
					}
					if j.State == "queued" && j.DispatchState == "never" {
						j.State = "cancelled"
						j.Result.Error = "DEVICE_REVOKED: never dispatched"
					} else {
						j.State = "outcome_unknown"
						j.Result.Error = "DEVICE_REVOKED: result not observable after revocation"
					}
					j.Updated = time.Now().UTC()
					if e2 = h.saveJob(j); e2 != nil {
						log.Printf("revoke job reconciliation failed job=%s: %v", j.ID, e2)
					}
				}
			}
			jsonReply(w, 200, d)
		case r.Method == "POST" && r.URL.Path == "/v1/transfers":
			h.createTransfer(w, r)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/chunk") && strings.HasPrefix(r.URL.Path, "/v1/transfers/"):
			h.chunkTransfer(w, r)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/final") && strings.HasPrefix(r.URL.Path, "/v1/transfers/"):
			h.stepTransfer(w, r, "/final", "transfer-final", 5*time.Minute)
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/abort") && strings.HasPrefix(r.URL.Path, "/v1/transfers/"):
			h.stepTransfer(w, r, "/abort", "transfer-abort", 15*time.Second)
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/data") && strings.HasPrefix(r.URL.Path, "/v1/transfers/"):
			h.transferData(w, r)
		case r.Method == "GET" && r.URL.Path == "/v1/transfers":
			h.listTransfers(w, r)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/v1/transfers/"):
			h.getTransfer(w, r)
		default:
			fail(w, 404, fmt.Errorf("unknown API operation"))
		}
	})
}
