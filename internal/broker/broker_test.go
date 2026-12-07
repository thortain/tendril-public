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
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"io"
	"math/big"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *Host {
	t.Helper()
	dir := tempRoot(t)
	c := Config{StateDir: filepath.Join(dir, "host"), ServerName: "example.invalid", Listen: "example.invalid:9443", API: "127.0.0.1:9444", AllowedCIDRs: []string{"192.168.0.0/24"}}
	if e := Init(c, filepath.Join(dir, "client.json")); e != nil {
		t.Fatal(e)
	}
	h, e := Open(c)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { h.Close() })
	return h
}
func apiRequest(t *testing.T, h *Host, path string, v any, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(v)
	r := httptest.NewRequest("POST", path, bytes.NewReader(b))
	if auth {
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	w := httptest.NewRecorder()
	h.handler().ServeHTTP(w, r)
	return w
}
func apiGet(t *testing.T, h *Host, path string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", path, nil)
	if auth {
		r.Header.Set("Authorization", "Bearer "+h.token)
	}
	w := httptest.NewRecorder()
	h.handler().ServeHTTP(w, r)
	return w
}
func TestJobsListBoundedFilteredAndDurable(t *testing.T) {
	h := fixture(t)
	d1 := protocol.Device{ID: "dev-a", Name: "a", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	d2 := protocol.Device{ID: "dev-b", Name: "b", Route: "termux", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d1); e != nil {
		t.Fatal(e)
	}
	if e := h.saveDevice(d2); e != nil {
		t.Fatal(e)
	}
	base := time.Now().UTC()
	jobs := []protocol.Job{
		{ID: "j-old", Digest: "d1", Request: protocol.Request{RequestID: "r-old", DeviceID: "dev-a", Route: "native", Profile: "operator", Operation: "exec"}, State: "succeeded", Created: base.Add(-time.Hour), Updated: base.Add(-time.Hour)},
		{ID: "j-run", Digest: "d2", Request: protocol.Request{RequestID: "r-run", DeviceID: "dev-b", Route: "termux", Profile: "operator", Operation: "exec", Content: []byte("big request content excluded from summaries")}, State: "running", Created: base, Updated: base, Result: protocol.Result{Stdout: []byte("abc")}},
		{ID: "j-new", Digest: "d3", Request: protocol.Request{RequestID: "r-new", DeviceID: "dev-a", Route: "native", Profile: "operator", Operation: "exec"}, State: "failed", Created: base.Add(time.Minute), Updated: base.Add(time.Minute), Result: protocol.Result{Error: "boom", Stdout: []byte("outdata"), Stderr: []byte("xy")}},
	}
	for _, j := range jobs {
		if e := h.saveJob(j); e != nil {
			t.Fatal(e)
		}
	}
	if w := apiGet(t, h, "/v1/jobs", false); w.Code != 401 {
		t.Fatalf("unauthenticated list accepted: %d", w.Code)
	}
	readPage := func(host *Host, path string) protocol.JobList {
		t.Helper()
		w := apiGet(t, host, path, true)
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", path, w.Code, w.Body.String())
		}
		var page protocol.JobList
		if e := json.Unmarshal(w.Body.Bytes(), &page); e != nil {
			t.Fatal(e)
		}
		return page
	}
	page := readPage(h, "/v1/jobs")
	all := page.Jobs
	if len(all) != 3 || all[0].ID != "j-new" || all[1].ID != "j-run" || all[2].ID != "j-old" {
		t.Fatalf("expected 3 summaries newest-first, got %+v", all)
	}
	// Nil, unpadded base64, and both padding lengths must count captured bytes,
	// rather than the size of their JSON base64 representation.
	if all[2].StdoutBytes != 0 || all[2].StderrBytes != 0 || all[1].StdoutBytes != len("abc") || all[0].StdoutBytes != len("outdata") || all[0].StderrBytes != len("xy") || all[0].Error != "boom" {
		t.Fatalf("summary byte accounting wrong: %+v", all)
	}
	page = readPage(h, "/v1/jobs?device_id=dev-a")
	if page.Total != 2 || len(page.Jobs) != 2 {
		t.Fatalf("device filter failed: %+v", page)
	}
	page = readPage(h, "/v1/jobs?route=termux&state=running")
	if page.Total != 1 || len(page.Jobs) != 1 || page.Jobs[0].ID != "j-run" {
		t.Fatalf("route/state filter failed: %+v", page)
	}
	page = readPage(h, "/v1/jobs?limit=1")
	if page.Total != 3 || page.Limit != 1 || len(page.Jobs) != 1 {
		t.Fatalf("limit failed: %+v", page)
	}
	if w := apiGet(t, h, "/v1/jobs?limit=0", true); w.Code != 400 {
		t.Fatalf("limit=0 accepted")
	}
	if w := apiGet(t, h, "/v1/jobs?limit=101", true); w.Code != 400 {
		t.Fatalf("limit=101 accepted")
	}
	h.Close()
	restored, e := Open(h.cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	page = readPage(restored, "/v1/jobs")
	if page.Total != 3 || len(page.Jobs) != 3 || page.Jobs[0].StdoutBytes != len("outdata") || page.Jobs[0].StderrBytes != len("xy") {
		t.Fatalf("list and byte counts did not survive reopen: %+v", page)
	}
}
func TestSubmissionIdentityAuthorizationAndDurability(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: ID(), Name: "fixture", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	h.conns[deviceKey(d.ID, d.Route)] = &connection{device: d, ready: true, lastReceived: time.Now().UTC(), out: make(chan protocol.Message, 64)}
	r := protocol.Request{Version: protocol.Version, RequestID: "intended-once", DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", Executable: "fixture", Args: []string{"literal;$`"}, TimeoutMS: 30000}
	if w := apiRequest(t, h, "/v1/jobs", r, false); w.Code != 401 {
		t.Fatalf("missing authentication accepted: %d", w.Code)
	}
	w := apiRequest(t, h, "/v1/jobs", r, true)
	if w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	var j protocol.Job
	json.Unmarshal(w.Body.Bytes(), &j)
	w = apiRequest(t, h, "/v1/jobs", r, true)
	var retry protocol.Job
	json.Unmarshal(w.Body.Bytes(), &retry)
	if w.Code != 200 || retry.ID != j.ID {
		t.Fatal("same request did not recover same durable job")
	}
	r.Args = append(r.Args, "changed")
	if w = apiRequest(t, h, "/v1/jobs", r, true); w.Code != 409 {
		t.Fatal("changed payload accepted under reused ID")
	}
	r.RequestID = "wrong-profile"
	r.Profile = "administrator"
	if w = apiRequest(t, h, "/v1/jobs", r, true); w.Code != 403 {
		t.Fatal("ungranted profile accepted")
	}
	r.RequestID = "offline"
	r.Profile = d.Profile
	delete(h.conns, deviceKey(d.ID, d.Route))
	if w = apiRequest(t, h, "/v1/jobs", r, true); w.Code != 409 {
		t.Fatal("offline command queued implicitly")
	}
	h.Close()
	restored, e := Open(h.cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	persisted, e := restored.loadJob(j.ID)
	if e != nil || persisted.Digest != j.Digest || persisted.State != "queued" {
		t.Fatal("accepted request did not survive broker reopen")
	}
}
func TestEnrollmentRetryAndSingleKeyBinding(t *testing.T) {
	h := fixture(t)
	w := apiRequest(t, h, "/v1/enrollments", EnrollmentSpec{Name: "fixture", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}, true)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	var reply struct {
		Token string `json:"token"`
	}
	json.Unmarshal(w.Body.Bytes(), &reply)
	csr := func() []byte {
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		b, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
		if e != nil {
			t.Fatal(e)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: b})
	}
	e := protocol.Enrollment{Token: reply.Token, CSR: csr()}
	a, err := h.Enroll(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.Enroll(context.Background(), e)
	if err != nil || a.Device.ID != b.Device.ID || !bytes.Equal(a.Certificate, b.Certificate) {
		t.Fatal("ambiguous enrollment retry changed identity")
	}
	e.CSR = csr()
	if _, err = h.Enroll(context.Background(), e); err == nil {
		t.Fatal("used token accepted another key")
	}
}
func TestCancelledQueuedEnvelopeNeverBecomesNewWork(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: ID(), Route: "native", Profile: "operator"}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	c := &connection{device: d, out: make(chan protocol.Message, 4)}
	j := protocol.Job{ID: ID(), Request: protocol.Request{RequestID: ID(), DeviceID: d.ID, Route: d.Route}, State: "queued", CancellationRequested: true, Expires: time.Now().Add(time.Minute)}
	j.Digest = protocol.Digest(j.Request)
	if e := h.saveJob(j); e != nil {
		t.Fatal(e)
	}
	if e := h.dispatch(c); e != nil {
		t.Fatal(e)
	}
	m := <-c.out
	if m.Job == nil || !m.Job.CancellationRequested {
		t.Fatal("unknown endpoint job lost its cancellation marker")
	}
}

func TestOfflineQueueRequiresOptInAndExpires(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: ID(), Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	base := protocol.Request{Version: protocol.Version, RequestID: ID(), DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	if w := apiRequest(t, h, "/v1/jobs", base, true); w.Code != 409 || !strings.Contains(w.Body.String(), "DEVICE_OFFLINE") {
		t.Fatalf("silent offline queueing accepted: %d %s", w.Code, w.Body.String())
	}
	base.RequestID = ID()
	base.QueueIfOffline = true
	base.QueueTTLMS = 60000
	w := apiRequest(t, h, "/v1/jobs", base, true)
	if w.Code != 202 {
		t.Fatalf("queued submission: %d %s", w.Code, w.Body.String())
	}
	var q protocol.Job
	if e := json.Unmarshal(w.Body.Bytes(), &q); e != nil {
		t.Fatal(e)
	}
	if q.State != "queued" || q.Expires.Before(time.Now().Add(55*time.Second)) {
		t.Fatalf("queue window wrong: %s %s", q.State, q.Expires)
	}
	if w = apiRequest(t, h, "/v1/jobs", base, true); w.Code != 200 {
		t.Fatalf("idempotent requeue: %d %s", w.Code, w.Body.String())
	}
	badTTL := base
	badTTL.RequestID = ID()
	badTTL.QueueTTLMS = 86400001
	if w = apiRequest(t, h, "/v1/jobs", badTTL, true); w.Code != 400 || !strings.Contains(w.Body.String(), "QUEUE_TTL_RANGE") {
		t.Fatalf("ttl bound: %d %s", w.Code, w.Body.String())
	}
	ttlNoOpt := base
	ttlNoOpt.RequestID = ID()
	ttlNoOpt.QueueIfOffline = false
	if w = apiRequest(t, h, "/v1/jobs", ttlNoOpt, true); w.Code != 400 || !strings.Contains(w.Body.String(), "QUEUE_TTL_REQUIRES_OPT_IN") {
		t.Fatalf("ttl without opt-in: %d %s", w.Code, w.Body.String())
	}
	if w := apiRequest(t, h, "/v1/jobs/"+q.ID+"/cancel", nil, true); w.Code != 200 {
		t.Fatalf("cancel while queued offline: %d %s", w.Code, w.Body.String())
	}
	stored, e := h.loadJob(q.ID)
	if e != nil || !stored.CancellationRequested {
		t.Fatal("queued offline cancellation was not durable")
	}
	c := &connection{device: d, out: make(chan protocol.Message, 4)}
	if e := h.dispatch(c); e != nil {
		t.Fatal(e)
	}
	m := <-c.out
	if m.Job == nil || m.Job.ID != q.ID || !m.Job.CancellationRequested {
		t.Fatal("cancelled queued job did not reconcile on reconnect")
	}
}

func TestRetentionSweepBoundsTerminalRecords(t *testing.T) {
	h := fixture(t)
	now := time.Now().UTC()
	saveAt := func(id, state string, age time.Duration) protocol.Job {
		r := protocol.Request{Version: protocol.Version, RequestID: "req-" + id, DeviceID: "d", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: id, Request: r, Digest: protocol.Digest(r), State: state, Created: now.Add(-age), Updated: now.Add(-age)}
		if e := h.saveJob(j); e != nil {
			t.Fatal(e)
		}
		return j
	}
	old := saveAt("old-succeeded", "succeeded", 800*time.Hour)
	unknown := saveAt("old-unknown", "outcome_unknown", 800*time.Hour)
	pending := saveAt("old-queued", "queued", 800*time.Hour)
	for i := 0; i < 1200; i++ {
		saveAt(fmt.Sprintf("fresh-%d", i), "succeeded", time.Duration(i)*time.Second)
	}
	var e error
	tb, _ := json.Marshal(Ticket{Spec: EnrollmentSpec{Name: "x"}, Expires: now.Add(-25 * time.Hour)})
	if _, e = h.db.Exec("INSERT INTO tickets(k,data) VALUES(?,?)", "stale", tb); e != nil {
		t.Fatal(e)
	}
	freshT, _ := json.Marshal(Ticket{Spec: EnrollmentSpec{Name: "y"}, Expires: now.Add(-1 * time.Hour)})
	if _, e = h.db.Exec("INSERT INTO tickets(k,data) VALUES(?,?)", "recent", freshT); e != nil {
		t.Fatal(e)
	}

	jd, td, e := h.SweepRetention()
	if e != nil {
		t.Fatal(e)
	}
	if jd != 203 || td != 1 {
		t.Fatalf("swept jobs=%d tickets=%d", jd, td)
	}
	if _, e = h.loadJob(old.ID); e == nil {
		t.Fatal("aged terminal record survived")
	}
	if retained, e := h.loadJob(unknown.ID); e != nil || retained.HistoryPruned {
		t.Fatal("aged outcome_unknown evidence was removed")
	}
	stored, e := h.loadJob(pending.ID)
	if e != nil || stored.State != "queued" {
		t.Fatal("non-terminal record was swept")
	}
	var count int
	if e = h.db.QueryRow("SELECT count(*) FROM jobs").Scan(&count); e != nil || count != 1000 {
		t.Fatalf("count after trim: %d (%v)", count, e)
	}
	var still int
	if e = h.db.QueryRow("SELECT count(*) FROM tickets").Scan(&still); e != nil || still != 1 {
		t.Fatalf("tickets after sweep: %d (%v)", still, e)
	}
	// A purged request ID is no longer replayed as the retained terminal job.
	// (The synthetic device is unregistered, so a purged request falls through
	// to the permission check instead of the dedup reply that a retained
	// record would short-circuit.)
	w := apiRequest(t, h, "/v1/jobs", old.Request, true)
	if w.Code == 200 {
		t.Fatalf("purged request was still replayed: %s", w.Body.String())
	}
}

func TestExpiredDispatchStillReconcilesEndpointOutcome(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: ID(), Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	c := &connection{device: d, out: make(chan protocol.Message, 8)}
	r := protocol.Request{Version: protocol.Version, RequestID: ID(), DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	j := protocol.Job{ID: ID(), Request: r, Digest: protocol.Digest(r), State: "queued", Expires: time.Now().Add(-time.Minute)}
	if e := h.saveJob(j); e != nil {
		t.Fatal(e)
	}
	if e := h.dispatch(c); e != nil {
		t.Fatal(e)
	}
	replay := <-c.out
	if replay.Job == nil || replay.Job.ID != j.ID {
		t.Fatal("expired delivery was not reconciled by original ID")
	}
	j.State = "succeeded"
	j.Seq = 4
	if e := h.record(c, j); e != nil {
		t.Fatal(e)
	}
	stored, e := h.loadJob(j.ID)
	if e != nil || stored.State != "succeeded" {
		t.Fatal("broker invented expiry and hid an observed endpoint success")
	}
	j.Result.Stdout = []byte("changed replay")
	if e = h.record(c, j); e == nil {
		t.Fatal("same sequence with different result was accepted")
	}
}

// tempRoot resolves symlinked temporary-directory parents (macOS exposes
// t.TempDir under the /var symlink) so strict path guards inspect the real
// location instead of rejecting the ancestor chain.
func tempRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if p, e := filepath.EvalSymlinks(dir); e == nil {
		return p
	}
	return dir
}

func TestDeviceTLSRejectsExpiredClientCertificate(t *testing.T) {
	caKey := ed25519.NewKeyFromSeed(make([]byte, 32))
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, e := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	if e != nil {
		t.Fatal(e)
	}
	ca, e := x509.ParseCertificate(caDER)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	srvTmpl := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), DNSNames: []string{"tendril.test"}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	srvKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	srvDER, e := x509.CreateCertificate(rand.Reader, srvTmpl, ca, srvKey.Public(), caKey)
	if e != nil {
		t.Fatal(e)
	}
	srvCert := tls.Certificate{Certificate: [][]byte{srvDER}, PrivateKey: srvKey}
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	srv := tls.NewListener(ln, deviceTLSConfig(srvCert, pool))
	go func() {
		for {
			c, e := srv.Accept()
			if e != nil {
				return
			}
			if tc, ok := c.(*tls.Conn); ok {
				if e = tc.Handshake(); e == nil {
					c.Write([]byte("ok"))
				}
			}
			c.Close()
		}
	}()
	client := func(notAfter time.Time) error {
		ct := &x509.Certificate{SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "dev", OrganizationalUnit: []string{"native"}}, NotBefore: notAfter.Add(-48 * time.Hour), NotAfter: notAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		ck := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
		cd, e := x509.CreateCertificate(rand.Reader, ct, ca, ck.Public(), caKey)
		if e != nil {
			return e
		}
		conn, e := tls.Dial("tcp", ln.Addr().String(), &tls.Config{ServerName: "tendril.test", RootCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, Certificates: []tls.Certificate{{Certificate: [][]byte{cd}, PrivateKey: ck}}})
		if e != nil {
			return e
		}
		defer conn.Close()
		buf := make([]byte, 2)
		_, e = io.ReadFull(conn, buf)
		if e != nil {
			return e
		}
		if string(buf) != "ok" {
			return errors.New("unexpected server response")
		}
		return nil
	}
	if e := client(time.Now().Add(24 * time.Hour)); e != nil {
		t.Fatalf("valid device certificate must connect: %v", e)
	}
	e = client(time.Now().Add(-time.Minute))
	if e == nil || !strings.Contains(e.Error(), "expired") {
		t.Fatalf("expired device certificate must be refused at the handshake, got: %v", e)
	}
}

func TestRevokeReconcilesNonTerminalJobs(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: "dev-r", Name: "r", Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	base := time.Now().UTC()
	for _, j := range []protocol.Job{
		{ID: "j-q", Digest: "a", Request: protocol.Request{RequestID: "rq", DeviceID: "dev-r", Route: "native", Profile: "operator", Operation: "exec"}, State: "queued", DispatchState: "never", Created: base, Updated: base},
		{ID: "j-a", Digest: "b", Request: protocol.Request{RequestID: "ra", DeviceID: "dev-r", Route: "native", Profile: "operator", Operation: "exec"}, State: "accepted", Created: base, Updated: base},
		{ID: "j-run", Digest: "c", Request: protocol.Request{RequestID: "rr", DeviceID: "dev-r", Route: "native", Profile: "operator", Operation: "exec"}, State: "running", Created: base, Updated: base},
		{ID: "j-done", Digest: "d", Request: protocol.Request{RequestID: "rd", DeviceID: "dev-r", Route: "native", Profile: "operator", Operation: "exec"}, State: "succeeded", Created: base, Updated: base},
		{ID: "j-other", Digest: "e", Request: protocol.Request{RequestID: "ro", DeviceID: "dev-s", Route: "native", Profile: "operator", Operation: "exec"}, State: "running", Created: base, Updated: base},
	} {
		if e := h.saveJob(j); e != nil {
			t.Fatal(e)
		}
	}
	body := []byte(`{"device_id":"dev-r","route":"native"}`)
	req := httptest.NewRequest("POST", "/v1/revoke", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.token)
	rec := httptest.NewRecorder()
	h.handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	js, e := h.allJobs()
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]string{"j-q": "cancelled", "j-a": "outcome_unknown", "j-run": "outcome_unknown", "j-done": "succeeded", "j-other": "running"}
	got := map[string]string{}
	for _, j := range js {
		got[j.ID] = j.State
	}
	for id, state := range want {
		if got[id] != state {
			t.Fatalf("job %s state %s want %s", id, got[id], state)
		}
	}
}

func TestStateLockSingleBrokerPerStateDir(t *testing.T) {
	h := fixture(t)
	c := h.cfg
	h2, e := Open(c)
	if e == nil {
		h2.Close()
		t.Fatal("a second broker on the same state directory must be refused")
	}
	if !strings.Contains(e.Error(), "another Tendril broker owns") {
		t.Fatalf("unexpected lock error: %v", e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	h3, e := Open(c)
	if e != nil {
		t.Fatalf("re-open after Close must succeed: %v", e)
	}
	if e = h3.Close(); e != nil {
		t.Fatal(e)
	}
}

func TestBackupRestoreRoundTripKeepsIdentity(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: "dev-bk", Name: "bk", Route: "native", Profile: "operator", Capabilities: []string{"exec"}, Online: true}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	j := protocol.Job{ID: "j-bk", Digest: "x", Request: protocol.Request{RequestID: "rbk", DeviceID: "dev-bk", Route: "native", Profile: "operator", Operation: "exec"}, State: "succeeded", Created: time.Now().UTC(), Updated: time.Now().UTC()}
	if e := h.saveJob(j); e != nil {
		t.Fatal(e)
	}
	c1 := h.cfg
	snap := filepath.Join(tempRoot(t), "snap.tar.gz")
	if e := Backup(c1.StateDir, snap); e != nil {
		t.Fatal(e)
	}
	if e := Backup(c1.StateDir, snap); e == nil || !strings.Contains(e.Error(), "BACKUP_EXISTS") {
		t.Fatalf("backup must not overwrite an existing snapshot: %v", e)
	}
	if e := h.Close(); e != nil {
		t.Fatal(e)
	}
	fresh := filepath.Join(tempRoot(t), "restored")
	if e := Restore(snap, fresh); e != nil {
		t.Fatal(e)
	}
	if e := Restore(snap, fresh); e == nil || !strings.Contains(e.Error(), "RESTORE_TARGET_BUSY") {
		t.Fatalf("restore into non-empty directory must refuse: %v", e)
	}
	c2 := c1
	c2.StateDir = fresh
	h2, e := Open(c2)
	if e != nil {
		t.Fatalf("restored broker must open: %v", e)
	}
	defer h2.Close()
	if !bytes.Equal(h2.ca.Raw, h.ca.Raw) {
		t.Fatal("restored broker must carry the same CA identity")
	}
	if string(h2.token) != string(h.token) {
		t.Fatal("restored broker must carry the same operator credential")
	}
	d2, e := h2.loadDevice("dev-bk", "native")
	if e != nil || d2.ID != "dev-bk" {
		t.Fatalf("device lost in restore: %v %v", d2, e)
	}
	js, e := h2.allJobs()
	if e != nil || len(js) != 1 || js[0].Request.RequestID != "rbk" {
		t.Fatalf("jobs lost in restore: %v %v", js, e)
	}
}

func TestConnectRecordsAnnouncedBuildVersion(t *testing.T) {
	h := fixture(t)
	seed := func(b []byte) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(bytes.Repeat(b, 32)) }
	srvKey := seed([]byte{7})
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "t"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true}
	caDER, e := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, seed([]byte{8}).Public(), seed([]byte{8}))
	if e != nil {
		t.Fatal(e)
	}
	ca, e := x509.ParseCertificate(caDER)
	if e != nil {
		t.Fatal(e)
	}
	issue := func(cn string, ou []string, key ed25519.PrivateKey, isClient bool) tls.Certificate {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn, OrganizationalUnit: ou}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		if isClient {
			tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		} else {
			tmpl.DNSNames = []string{"tendril.test"}
			tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		}
		der, e := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), seed([]byte{8}))
		if e != nil {
			t.Fatal(e)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	srvCert := issue("srv", nil, srvKey, false)
	cliCert := issue("dev-ver", []string{"native"}, seed([]byte{6}), true)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	gs := grpc.NewServer(grpc.Creds(credentials.NewTLS(deviceTLSConfig(srvCert, pool))))
	protocol.Register(gs, h)
	go gs.Serve(ln)
	defer gs.Stop()
	cc, e := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cliCert}, RootCAs: pool, ServerName: "tendril.test", MinVersion: tls.VersionTLS13})))
	if e != nil {
		t.Fatal(e)
	}
	defer cc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, e := protocol.Connect(ctx, cc)
	if e != nil {
		t.Fatal(e)
	}
	d := protocol.Device{ID: "dev-ver", Name: "ver", Route: "native", Profile: "operator", Capabilities: []string{"exec"}, Version: "9.9.9-stamped"}
	leaf, e := x509.ParseCertificate(cliCert.Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	d.PublicKeySHA256 = publicKeyDigest(leaf.RawSubjectPublicKeyInfo)
	if e = h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Device: &d}); e != nil {
		t.Fatal(e)
	}
	w, e := protocol.Recv(stream)
	if e != nil {
		t.Fatal(e)
	}
	if w.Kind != "welcome" {
		t.Fatalf("welcome required, got %s", w.Kind)
	}
	got, e := h.loadDevice("dev-ver", "native")
	if e != nil {
		t.Fatal(e)
	}
	if got.Version != "9.9.9-stamped" {
		t.Fatalf("announced version not recorded: %q", got.Version)
	}
	rec := apiGet(t, h, "/v1/devices", true)
	if !strings.Contains(rec.Body.String(), `"version":"9.9.9-stamped"`) && !strings.Contains(rec.Body.String(), `"version": "9.9.9-stamped"`) {
		t.Fatalf("device list must surface version: %s", rec.Body.String())
	}
}

func TestTransfersListMergesLiveOffsets(t *testing.T) {
	h := fixture(t)
	base := protocol.Transfer{RequestID: "tr-1", DeviceID: "d", Route: "native", Profile: "operator", Direction: "upload", Path: "/tmp/x", WriteMode: "create", Size: 100, Digest: "x"}
	now := time.Now().UTC()
	old := base
	old.ID, old.Offset, old.State, old.Created = "t-old", 40, "staged", now.Add(-time.Hour)
	young := base
	young.ID, young.Offset, young.State, young.RequestID, young.Created = "t-young", 10, "staged", "tr-2", now
	for _, tr := range []protocol.Transfer{old, young} {
		if e := h.saveTransfer(tr); e != nil {
			t.Fatal(e)
		}
	}
	h.transferOffsets["t-old"] = 77
	rec := apiGet(t, h, "/v1/transfers", true)
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var v struct {
		Transfers []protocol.Transfer `json:"transfers"`
	}
	if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
		t.Fatal(e)
	}
	if len(v.Transfers) != 2 || v.Transfers[0].ID != "t-young" || v.Transfers[1].ID != "t-old" {
		t.Fatalf("order/count wrong: %+v", v.Transfers)
	}
	if v.Transfers[1].Offset != 77 {
		t.Fatalf("live offset not merged: %d", v.Transfers[1].Offset)
	}
}

func mtlsStreamsFixture(t *testing.T, h *Host, deviceID, route string) *grpc.ClientConn {
	t.Helper()
	seed := func(b []byte) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(bytes.Repeat(b, 32)) }
	caKey := seed([]byte{8})
	caTmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "t"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true}
	caDER, e := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	if e != nil {
		t.Fatal(e)
	}
	ca, e := x509.ParseCertificate(caDER)
	if e != nil {
		t.Fatal(e)
	}
	issue := func(cn string, ou []string, key ed25519.PrivateKey, isClient bool) tls.Certificate {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn, OrganizationalUnit: ou}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		if isClient {
			tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		} else {
			tmpl.DNSNames = []string{"tendril.test"}
			tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		}
		der, e := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), caKey)
		if e != nil {
			t.Fatal(e)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	srvCert := issue("srv", nil, seed([]byte{7}), false)
	cliCert := issue(deviceID, []string{route}, seed([]byte{9}), true)
	d, e := h.loadDevice(deviceID, route)
	if e != nil {
		t.Fatal(e)
	}
	leaf, e := x509.ParseCertificate(cliCert.Certificate[0])
	if e != nil {
		t.Fatal(e)
	}
	d.CredentialID = leaf.Subject.SerialNumber
	d.PublicKeySHA256 = publicKeyDigest(leaf.RawSubjectPublicKeyInfo)
	if e = h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	gs := grpc.NewServer(grpc.Creds(credentials.NewTLS(deviceTLSConfig(srvCert, pool))))
	protocol.Register(gs, h)
	go gs.Serve(ln)
	t.Cleanup(gs.Stop)
	cc, e := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cliCert}, RootCAs: pool, ServerName: "tendril.test", MinVersion: tls.VersionTLS13})))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cc.Close() })
	return cc
}

func TestReenrollmentOfExistingDevice(t *testing.T) {
	h := fixture(t)
	id := ""
	ticket := func() string {
		spec := EnrollmentSpec{Name: "reenrolled", Route: "native", Profile: "operator", Capabilities: []string{"exec", "terminal"}}
		if id != "" {
			spec.DeviceID = id
		}
		w := apiRequest(t, h, "/v1/enrollments", spec, true)
		if w.Code != 201 {
			t.Fatalf("ticket: %d %s", w.Code, w.Body.String())
		}
		var reply struct {
			Token string `json:"token"`
		}
		json.Unmarshal(w.Body.Bytes(), &reply)
		return reply.Token
	}
	csrPEM := func() []byte {
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		b, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
		if e != nil {
			t.Fatal(e)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: b})
	}
	r1, e := h.Enroll(context.Background(), protocol.Enrollment{Token: ticket(), CSR: csrPEM()})
	if e != nil {
		t.Fatalf("first enrollment: %v", e)
	}
	id = r1.Device.ID
	r2, e := h.Enroll(context.Background(), protocol.Enrollment{Token: ticket(), CSR: csrPEM()})
	if e != nil {
		t.Fatalf("re-enrollment of an existing logical device must succeed: %v", e)
	}
	if r1.Device.ID != r2.Device.ID {
		t.Fatal("logical identity changed across re-enrollment")
	}
	if bytes.Equal(r1.Certificate, r2.Certificate) {
		t.Fatal("re-enrollment returned the old certificate")
	}
	d, e := h.loadDevice(id, "native")
	if e != nil {
		t.Fatal(e)
	}
	if d.CertNotAfter.IsZero() || d.Revoked {
		t.Fatalf("re-enrolled record wrong: %+v", d)
	}
	// A revoked device comes back only through an explicit re-enrollment.
	d.Revoked = true
	if e = h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	if _, e = h.Enroll(context.Background(), protocol.Enrollment{Token: ticket(), CSR: csrPEM()}); e != nil {
		t.Fatalf("re-enrolling a revoked device: %v", e)
	}
	if d, e = h.loadDevice(id, "native"); e != nil || d.Revoked {
		t.Fatalf("revocation survived explicit re-admission: %+v (%v)", d, e)
	}
}

func TestDisconnectStampsLastSeen(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-seen", Route: "native", Profile: "operator", Name: "s", Capabilities: []string{"exec"}}); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, "dev-seen", "native")
	ctx, cancel := context.WithCancel(context.Background())
	stream, e := protocol.Connect(ctx, cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-seen", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v", e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	connected := time.Now().UTC()
	time.Sleep(1100 * time.Millisecond)
	// An idle heartbeat is accepted without closing the stream.
	if e = protocol.Send(stream, protocol.Message{Kind: "heartbeat", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	var d protocol.Device
	for {
		d, e = h.loadDevice("dev-seen", "native")
		if e != nil {
			t.Fatal(e)
		}
		if d.LastSeen.After(connected) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("LastSeen not stamped at disconnect: %+v", d)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if d.Online {
		t.Fatal("device still online after disconnect")
	}
}

func TestStreamCertificateRenewal(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-renew", Route: "native", Profile: "operator", Name: "r", Capabilities: []string{"exec"}}); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, "dev-renew", "native")
	stream, e := protocol.Connect(context.Background(), cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-renew", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v", e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "renew", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	var pemBytes []byte
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		m, e = protocol.Recv(stream)
		if e != nil {
			t.Fatalf("recv cert frame: %v", e)
		}
		if m.Kind == "cert" {
			pemBytes = []byte(m.CertPEM)
			break
		}
	}
	if pemBytes == nil {
		t.Fatal("no cert frame")
	}
	blk, _ := pem.Decode(pemBytes)
	leaf, e := x509.ParseCertificate(blk.Bytes)
	if e != nil {
		t.Fatal(e)
	}
	if leaf.Subject.CommonName != "dev-renew" || len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != "native" {
		t.Fatalf("identity changed: %+v", leaf.Subject)
	}
	if time.Until(leaf.NotAfter) < 80*24*time.Hour {
		t.Fatalf("reissued expiry not extended: %v", leaf.NotAfter)
	}
	wantKey := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32)).Public()
	if !leaf.PublicKey.(ed25519.PublicKey).Equal(wantKey) {
		t.Fatal("reissued certificate uses a different public key")
	}
	pool := x509.NewCertPool()
	pool.AddCert(h.ca)
	if _, e = leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); e != nil {
		t.Fatalf("reissued chain does not verify against broker CA: %v", e)
	}
	d, e := h.loadDevice("dev-renew", "native")
	if e != nil || d.CertNotAfter.IsZero() {
		t.Fatalf("device record not stamped with renewal expiry: %+v", d)
	}
	// Revocation must reach the renewal path, not just connect and dispatch.
	d.Revoked = true
	if e = h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "renew", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatalf("send after revoke: %v", e)
	}
	if _, e = protocol.Recv(stream); e == nil {
		t.Fatal("renewal after revocation kept the stream open")
	}
}

func TestListLiveSessions(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-vis", Route: "native", Profile: "operator", Name: "v", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	if rec := apiGet(t, h, "/v1/sessions", true); rec.Code != 200 {
		t.Fatalf("empty list: %d %s", rec.Code, rec.Body.String())
	} else if !strings.Contains(rec.Body.String(), `"sessions":[]`) {
		t.Fatalf("empty list body: %s", rec.Body.String())
	}
	cc := mtlsStreamsFixture(t, h, "dev-vis", "native")
	stream, e := protocol.Connect(context.Background(), cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-vis", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v", e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	var sid string
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "dev-vis", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
		if rec.Code == 201 {
			var v struct {
				SessionID string `json:"session_id"`
			}
			if e = json.Unmarshal(rec.Body.Bytes(), &v); e != nil || v.SessionID == "" {
				t.Fatalf("create body: %v %s", e, rec.Body.String())
			}
			sid = v.SessionID
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	rec := apiGet(t, h, "/v1/sessions", true)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), sid) || !strings.Contains(rec.Body.String(), "dev-vis") {
		t.Fatalf("list after create: %d %s", rec.Code, rec.Body.String())
	}
	apiRequest(t, h, "/v1/sessions/"+sid+"/close", map[string]any{}, true)
	if pending := apiGet(t, h, "/v1/sessions", true); !strings.Contains(pending.Body.String(), `"closing":true`) {
		t.Fatal("pending cleanup disappeared from the operator view")
	}
	confirmSessionClosed(h, sid)
	if rec = apiGet(t, h, "/v1/sessions", true); strings.Contains(rec.Body.String(), sid) {
		t.Fatalf("closed session still listed: %s", rec.Body.String())
	}
}

func TestTerminalSessionRelay(t *testing.T) {
	h := fixture(t)
	if e := h.saveDevice(protocol.Device{ID: "dev-sess", Route: "native", Profile: "operator", Name: "d", Capabilities: []string{"terminal"}}); e != nil {
		t.Fatal(e)
	}
	if e := h.saveDevice(protocol.Device{ID: "dev-plain", Route: "native", Profile: "operator", Name: "p", Capabilities: []string{"exec"}}); e != nil {
		t.Fatal(e)
	}
	cc := mtlsStreamsFixture(t, h, "dev-sess", "native")
	stream, e := protocol.Connect(context.Background(), cc)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-sess", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	m, e := protocol.Recv(stream)
	if e != nil || m.Kind != "welcome" {
		t.Fatalf("welcome: %v %+v", e, m)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	// Capability refusal: dev-plain has a live ready stream but lacks the
	// "terminal" capability, so the gate (not offline state) must answer.
	ccPlain := mtlsStreamsFixture(t, h, "dev-plain", "native")
	streamPlain, e := protocol.Connect(context.Background(), ccPlain)
	if e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(streamPlain, protocol.Message{Kind: "hello", Version: protocol.Version, Device: &protocol.Device{ID: "dev-plain", Route: "native", Profile: "operator"}}); e != nil {
		t.Fatal(e)
	}
	if m, e = protocol.Recv(streamPlain); e != nil || m.Kind != "welcome" {
		t.Fatalf("plain welcome: %v", e)
	}
	if e = protocol.Send(streamPlain, protocol.Message{Kind: "ready", Version: protocol.Version, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	postUntil := func(body map[string]any, want int) *httptest.ResponseRecorder {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		var rec *httptest.ResponseRecorder
		for {
			rec = apiRequest(t, h, "/v1/sessions", body, true)
			if rec.Code == want || time.Now().After(deadline) {
				return rec
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	rec := postUntil(map[string]any{"device_id": "dev-plain", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, 403)
	if rec.Code != 403 {
		t.Fatalf("capability gate: %d %s", rec.Code, rec.Body.String())
	}
	// Device offline refusal for an unconnected device.
	rec = apiRequest(t, h, "/v1/sessions", map[string]any{"device_id": "no-such", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, true)
	if rec.Code != 409 {
		t.Fatalf("offline: %d", rec.Code)
	}
	rec = postUntil(map[string]any{"device_id": "dev-sess", "route": "native", "profile": "operator", "cols": 80, "rows": 24}, 201)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if e = json.Unmarshal(rec.Body.Bytes(), &created); e != nil || created.SessionID == "" {
		t.Fatalf("session id: %v %s", e, rec.Body.String())
	}
	m, e = protocol.Recv(stream)
	if e != nil || m.Kind != "session" || m.Session == nil || m.Session.Op != "open" || m.Session.ID != created.SessionID || m.Session.Cols != 80 {
		t.Fatalf("open frame: %v %+v", e, m)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "session", Version: protocol.Version, Session: &protocol.SessionFrame{ID: created.SessionID, Op: "open-ack"}, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "session", Version: protocol.Version, Session: &protocol.SessionFrame{ID: created.SessionID, Op: "output"}, Epoch: m.Epoch, Data: []byte("term-out")}); e != nil {
		t.Fatal(e)
	}
	poll := func() (frames []PolledFrame, closed bool) {
		t.Helper()
		rec := apiGet(t, h, "/v1/sessions/"+created.SessionID+"/poll?wait=200ms", true)
		if rec.Code != 200 {
			t.Fatalf("poll: %d %s", rec.Code, rec.Body.String())
		}
		var v struct {
			Frames []PolledFrame `json:"frames"`
			Closed bool          `json:"closed"`
		}
		if e = json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		return v.Frames, v.Closed
	}
	frames, closed := poll()
	if closed || len(frames) < 2 || frames[0].Op != "open-ack" {
		t.Fatalf("poll frames: %+v closed=%v", frames, closed)
	}
	if frames[1].Op != "output" || string(frames[1].Data) != "term-out" {
		t.Fatalf("output frame lost its bytes: %+v", frames)
	}
	// Input flows to the endpoint stream with payload intact.
	rec = apiRequest(t, h, "/v1/sessions/"+created.SessionID+"/input", map[string]any{"data": []byte("pwd\n")}, true)
	if rec.Code != 200 {
		t.Fatalf("input: %d %s", rec.Code, rec.Body.String())
	}
	m, e = protocol.Recv(stream)
	if e != nil || m.Kind != "session" || m.Session.Op != "input" || string(m.Data) != "pwd\n" {
		t.Fatalf("input frame: %v %+v data=%q", e, m, m.Data)
	}
	// Endpoint ends the session; the poller learns exactly once.
	if e = protocol.Send(stream, protocol.Message{Kind: "session", Version: protocol.Version, Session: &protocol.SessionFrame{ID: created.SessionID, Op: "closed", Exit: 0}, Epoch: m.Epoch}); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		frames, closed = poll()
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closed never observed")
		}
	}
	sawClosed := false
	for _, f := range frames {
		if f.Op == "closed" && f.Exit == 0 {
			sawClosed = true
		}
	}
	if !sawClosed {
		t.Fatalf("closed frame missing: %+v", frames)
	}
	if rec = apiRequest(t, h, "/v1/sessions/"+created.SessionID+"/input", map[string]any{"data": []byte("x")}, true); rec.Code != 404 {
		t.Fatalf("input after close: %d", rec.Code)
	}
}

func TestRecordAdoptsUnknownJobAfterRestore(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: ID(), Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	c := &connection{device: d, out: make(chan protocol.Message, 8)}
	// A terminal record this (restored) broker never saw, replayed by the
	// endpoint's own journal: adopt and ack instead of wedging the stream.
	r := protocol.Request{Version: protocol.Version, RequestID: ID(), DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	j := protocol.Job{ID: ID(), Request: r, Digest: protocol.Digest(r), State: "succeeded", Seq: 3, Result: protocol.Result{Stdout: []byte("done-before-snapshot")}}
	if e := h.record(c, j); e != nil {
		t.Fatalf("record of an unknown but self-consistent job: %v", e)
	}
	m := <-c.out
	if m.Kind != "ack" || m.JobID != j.ID || m.Seq != j.Seq {
		t.Fatalf("no honest ack for adopted record: %+v", m)
	}
	if stored, e := h.loadJob(j.ID); e != nil || stored.State != "succeeded" {
		t.Fatal("adopted record was not persisted")
	}
	// A foreign device cannot launder arbitrary history through the stream.
	other := protocol.Device{ID: ID(), Route: "native"}
	oc := &connection{device: other, out: make(chan protocol.Message, 4)}
	foreign := protocol.Job{ID: ID(), Request: r, Digest: protocol.Digest(r), State: "succeeded"}
	if e := h.record(oc, foreign); e == nil {
		t.Fatal("record from a mismatched stream identity was adopted")
	}
	// Tampered self-digest must be refused for an unknown job too.
	t2 := protocol.Job{ID: ID(), Request: r, Digest: "deadbeef", State: "succeeded"}
	if e := h.record(c, t2); e == nil {
		t.Fatal("self-inconsistent record was adopted")
	}
}
