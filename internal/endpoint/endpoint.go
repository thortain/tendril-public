// Package endpoint implements the outbound-only native Tendril executor.
package endpoint

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

type runner struct {
	notificationSession string
	notificationEpoch   string
	notificationJobs    map[string]string
	notificationLast    time.Time
	presenceConnected   atomic.Bool
	presenceChanged     chan struct{}
	updating            atomic.Bool
	transferPruning     atomic.Bool
	transferPruneNext   atomic.Int64
	config              protocol.Config
	identity            protocol.Identity
	journal             *journal
	journalReceipts     bool
	replay              *journalReplay // guarded by mu
	mu                  sync.Mutex
	jobs                map[string]protocol.Job
	sessions            map[string]*ptySession
	sessionOut          chan protocol.Message
	running             map[string]context.CancelFunc
	changed             chan struct{}
	wake                chan struct{}
	fatal               chan error
	certs               *certSwap

	// Local health state is guarded by mu.
	lastRegistered time.Time
	started        time.Time
}

// Run owns one local state directory until ctx is cancelled. Network failures
// reconnect without restarting a running OS operation.
// Run starts the endpoint loop. RunWithHealth additionally serves a
// loopback-only local health page for presence surfaces (trays,
// notifications): agent state without any broker operator credential.
func Run(ctx context.Context, configPath string) error {
	return RunWithHealth(ctx, configPath, "")
}

func RunWithHealth(ctx context.Context, configPath, healthAddr string) error {
	c, err := readConfig(configPath)
	if err != nil {
		return err
	}
	if c.PresenceFile != "" && !filepath.IsAbs(c.PresenceFile) {
		return fmt.Errorf("presence_file must be absolute")
	}
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		return err
	}
	unlock, err := lockState(filepath.Join(c.StateDir, "endpoint.lock"))
	if err != nil {
		return fmt.Errorf("single-runner lock: %w", err)
	}
	defer unlock()
	if err = enroll(ctx, configPath, &c); err != nil {
		return err
	}
	t, err := trustedTLS(c)
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	if c.DeviceID == "" || leaf.Subject.CommonName != c.DeviceID {
		return fmt.Errorf("certificate/config device identity mismatch")
	}
	certs := &certSwap{cur: cert, leaf: leaf, certFile: c.CertFile, keyFile: c.KeyFile}
	// GetClientCertificate (not the static Certificates list) so a renewed
	// chain served by certSwap takes effect on the next dial without
	// rebuilding the shared TLS config.
	t.GetClientCertificate = certs.clientCert
	j, jobs, err := openJournal(filepath.Join(c.StateDir, "journal"), c.JournalRetentionHours)
	if err != nil {
		return err
	}
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	r := &runner{notificationSession: hex.EncodeToString(nonce), notificationJobs: map[string]string{}, config: c, identity: observeIdentity(), journal: j, jobs: jobs, sessions: map[string]*ptySession{}, sessionOut: make(chan protocol.Message, 256), changed: make(chan struct{}, 1), wake: make(chan struct{}, 1), fatal: make(chan error, 1), certs: certs, started: time.Now().UTC()}
	r.presenceChanged = make(chan struct{}, 1)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	presenceDone := make(chan struct{})
	go func() { defer close(presenceDone); r.presenceLoop(runCtx) }()
	defer func() { stop(); <-presenceDone }()
	done := make(chan struct{})
	go func() { defer close(done); r.work(runCtx) }()
	if healthAddr != "" {
		h, err := newHealthServer(healthAddr, r)
		if err != nil {
			return err
		}
		defer h.shutdown()
	}
	defer func() { stop(); <-done }()
	delay := time.Second
	for runCtx.Err() == nil {
		conn, err := dial(c, t)
		if err == nil {
			err = r.session(runCtx, conn)
			conn.Close()
			if errors.Is(err, errUpdateDrain) {
				r.waitForUpdater(runCtx)
				continue
			}
		}
		if runCtx.Err() != nil {
			return nil
		}
		select {
		case err := <-r.fatal:
			return err
		default:
		}
		// This log contains connection diagnostics only, never command bodies,
		// captured output, certificate material or enrollment tokens.
		log.Printf("broker connection ended: %v; reconnecting", err)
		timer := time.NewTimer(delay)
		select {
		case <-runCtx.Done():
			timer.Stop()
			return nil
		case err := <-r.fatal:
			timer.Stop()
			return err
		case <-timer.C:
		}
		if delay < 10*time.Second {
			delay *= 2
			if delay > 10*time.Second {
				delay = 10 * time.Second
			}
		}
	}
	return nil
}

func observeIdentity() protocol.Identity {
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	account := os.Getenv("USER")
	if account == "" {
		account = os.Getenv("USERNAME")
	}
	uid := ""
	if os.Getuid() >= 0 {
		uid = strconv.Itoa(os.Getuid())
	}
	if u, err := user.Current(); err == nil {
		account = u.Username
		uid = u.Uid
	}
	if account == "" {
		account = "uid:" + uid
	}
	account = identityAccount(account, uid)
	return protocol.Identity{Account: account, UID: uid, OS: runtime.GOOS, Arch: runtime.GOARCH, Hostname: host, Home: home, PID: os.Getpid(), Supervision: supervisionDescription()}
}

func (r *runner) notify() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}
func (r *runner) saveLocked(j protocol.Job) error {
	j.Result.Error = boundedError(j.Result.Error)
	j.Updated = time.Now().UTC()
	j.Seq++
	if err := r.journal.save(j); err != nil {
		select {
		case r.fatal <- fmt.Errorf("journal persistence failed: %w", err):
		default:
		}
		return err
	}
	r.jobs[j.ID] = j
	r.notify()
	return nil
}

func boundedError(value string) string {
	value = strings.ToValidUTF8(value, "�")
	if len(value) <= protocol.MaxErrorText {
		return value
	}
	const suffix = " [error text truncated]"
	value = value[:protocol.MaxErrorText-len(suffix)]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value + suffix
}

func (r *runner) accept(j protocol.Job) (*protocol.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j.ID == "" || j.Digest != protocol.Digest(j.Request) {
		return nil, fmt.Errorf("REQUEST_DIGEST_MISMATCH")
	}
	if previous, ok := r.jobs[j.ID]; ok {
		if previous.Digest != j.Digest {
			return nil, fmt.Errorf("JOB_ID_CONFLICT")
		}
		if j.CancellationRequested && !protocol.Terminal(previous.State) {
			previous.CancellationRequested = true
			if previous.State == "accepted" {
				previous.State = "cancelled"
				previous.Result.Termination = "prevented before launch"
			}
			if err := r.saveLocked(previous); err != nil {
				return nil, err
			}
			if cancel := r.running[j.ID]; cancel != nil {
				cancel()
			}
			previous = r.jobs[j.ID]
		}
		r.notify()
		return &previous, nil
	}
	rj := j
	rj.Identity = r.identity
	rj.Result = protocol.Result{Encoding: "raw-bytes"}
	reject := ""
	if err := j.Request.Validate(); err != nil {
		reject = err.Error()
	}
	if j.Request.DeviceID != r.config.DeviceID || j.Request.Route != r.config.Route || j.Request.Profile != r.config.Profile || !protocol.CapabilityAllowed(r.config.Capabilities, j.Request.Operation) {
		reject = "PERMISSION_DENIED: target, route, profile or capability"
	}
	status := r.updaterStatus()
	if j.Request.Operation == "notification.send" {
		if j.Created.IsZero() || j.Expires.IsZero() || j.Expires.After(j.Created.Add(30*time.Second)) {
			reject = "INVALID_NOTIFICATION_EXPIRY"
		}
		if r.notificationEpoch == "" {
			reject = "DEVICE_OFFLINE"
		}
		n := r.notificationStatus()
		if n == nil || !n.Available || n.SessionID != j.Request.NotificationSession {
			reject = "NOTIFICATION_UNAVAILABLE_OR_SESSION_CHANGED"
		}
	}
	if j.Request.Operation == "agent.update" && (r.config.Route == "adb" || status == nil || !status.Available) {
		reject = "UPDATER_UNAVAILABLE"
	}
	if !r.journal.canAccept(r.jobs) {
		// Make room first: terminal, broker-acknowledged records past the
		// retention window are safe to drop; only then is work refused.
		if err := r.journal.makeRoomLocked(r.jobs, time.Now().UTC(), r.journalReceipts); err != nil {
			select {
			case r.fatal <- fmt.Errorf("journal compaction failed: %w", err):
			default:
			}
			return nil, err
		}
		if !r.journal.canAccept(r.jobs) {
			reject = "RESOURCE_LIMIT: endpoint journal capacity protected; reconcile retained work/receipts or broker receipt support"
		}
	}
	if reject != "" {
		rj.State = "failed"
		rj.Result.Error = reject
		rj.Seq++
		rj.Updated = time.Now().UTC()
		return &rj, nil
	}
	if j.CancellationRequested {
		rj.State = "cancelled"
		rj.Result.Termination = "prevented before launch"
	} else if j.Expires.IsZero() || time.Now().After(j.Expires) {
		rj.State = "expired"
		rj.Result.Error = "DEADLINE_EXPIRED: execution did not start"
	} else {
		rj.State = "accepted"
		rj.AcceptedAt = time.Now().UTC()
	}
	if err := r.saveLocked(rj); err != nil {
		return nil, err
	}
	if j.Request.Operation == "notification.send" && !protocol.Terminal(rj.State) {
		if r.notificationJobs == nil {
			r.notificationJobs = map[string]string{}
		}
		r.notificationJobs[j.ID] = r.notificationEpoch
	}
	if !protocol.Terminal(rj.State) {
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	saved := r.jobs[j.ID]
	return &saved, nil
}

func (r *runner) cancelJob(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return nil
	}
	if protocol.Terminal(j.State) {
		return nil
	}
	j.CancellationRequested = true
	if j.State == "accepted" {
		j.State = "cancelled"
		j.Result.Termination = "prevented before launch"
	}
	if err := r.saveLocked(j); err != nil {
		return err
	}
	if cancel := r.running[id]; cancel != nil {
		cancel()
	}
	return nil
}

// markAck persists the highest broker-acknowledged sequence per job; the
// journal pruner uses it to prove the broker already holds a terminal record.
func (r *runner) markAck(id string, seq uint64, sessionStarted time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.journal.markAck(r.jobs, id, seq); e != nil {
		log.Printf("journal ack mark failed job=%s: %v", id, e)
		return
	}
	if p := r.replay; p != nil && p.started.Equal(sessionStarted) {
		if want, ok := p.pending[id]; ok && want == seq {
			delete(p.pending, id)
			p.progress.Acknowledged++
		}
	}
	j, ok := r.jobs[id]
	if ok && j.Request.Operation == "agent.update" && j.State == "succeeded" && j.AckSeq >= j.Seq && j.StartedAt.After(sessionStarted) && j.FinishedAt.After(sessionStarted) && time.Now().Before(j.Expires) {
		b, _ := json.Marshal(updatecontrol.Signal{JobID: j.ID, Expires: j.Expires})
		if err := atomicWrite(updatecontrol.SignalPath(r.config.StateDir), b, 0600); err != nil {
			log.Printf("updater signal failed: %v", err)
		}
	}
}

// prune drops terminal, broker-acknowledged replay records past the
// retention window.
func (r *runner) prune() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.journal.pruneLocked(r.jobs, time.Now().UTC(), r.journal.retention)
	if n > 0 {
		log.Printf("journal pruned %d acknowledged terminal records", n)
	}
	return n
}

func (r *runner) snapshots() []protocol.Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]protocol.Job, 0, len(r.jobs))
	for _, j := range r.jobs {
		out = append(out, j)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Reads may observe files while commands/writes are active. Callers requiring a
// post-write snapshot must await that write's terminal result first. Arbitrary
// exec and files.write keep their single ordered lane; total concurrency is two.
func readOnlyJob(j protocol.Job) bool {
	return j.Request.Operation == "files.read" || j.Request.Operation == "files.stat" || j.Request.Operation == "files.list"
}

func (r *runner) work(ctx context.Context) {
	var workers sync.WaitGroup
	defer workers.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-tick.C:
		}
		for ctx.Err() == nil {
			r.mu.Lock()
			if r.running == nil {
				r.running = map[string]context.CancelFunc{}
			}
			busy := [2]bool{}
			for id := range r.running {
				lane := 0
				if readOnlyJob(r.jobs[id]) {
					lane = 1
				}
				busy[lane] = true
			}
			var next protocol.Job
			found := false
			now := time.Now().UTC()
			for _, j := range r.jobs {
				if j.State != "accepted" {
					continue
				}
				// Expiry is observed even while its lane is busy; expired work never starts.
				if !now.Before(j.Expires) {
					j.State = "expired"
					j.Result.Error = "DEADLINE_EXPIRED: execution did not start"
					if err := r.saveLocked(j); err != nil {
						r.mu.Unlock()
						return
					}
					continue
				}
				lane := 0
				if readOnlyJob(j) {
					lane = 1
				}
				if !busy[lane] && (!found || j.Created.Before(next.Created)) {
					next = j
					found = true
				}
			}
			if !found {
				r.mu.Unlock()
				break
			}
			next.State = "starting"
			if err := r.saveLocked(next); err != nil {
				r.mu.Unlock()
				return
			}
			jobCtx, cancel := context.WithTimeout(ctx, time.Duration(next.Request.TimeoutMS)*time.Millisecond)
			r.running[next.ID] = cancel
			r.mu.Unlock()
			workers.Add(1)
			go func(job protocol.Job) { defer workers.Done(); r.runJob(jobCtx, job, cancel) }(next)
		}
	}
}

func (r *runner) runJob(ctx context.Context, next protocol.Job, cancel context.CancelFunc) {
	onStart := func() error {
		r.mu.Lock()
		defer r.mu.Unlock()
		j := r.jobs[next.ID]
		j.State = "running"
		j.StartedAt = time.Now().UTC()
		return r.saveLocked(j)
	}
	onProgress := func(result protocol.Result) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		j := r.jobs[next.ID]
		if j.State != "running" {
			return nil
		}
		j.Result = result
		return r.saveLocked(j)
	}
	state := "succeeded"
	var result protocol.Result
	if next.Request.Operation == "notification.send" {
		r.mu.Lock()
		sameEpoch := r.notificationEpoch != "" && r.notificationJobs[next.ID] == r.notificationEpoch
		rateLimited := sameEpoch && time.Since(r.notificationLast) < time.Second
		if sameEpoch && !rateLimited {
			r.notificationLast = time.Now()
		}
		r.mu.Unlock()
		n := r.notificationStatus()
		if next.Expires.IsZero() || !time.Now().Before(next.Expires) {
			state = "expired"
			result.Error = "DEADLINE_EXPIRED: notification did not start"
		} else if rateLimited {
			state = "failed"
			result.Error = "NOTIFICATION_RATE_LIMIT"
		} else if !sameEpoch || ctx.Err() != nil || n == nil || !n.Available || n.SessionID != next.Request.NotificationSession {
			state = "failed"
			result.Error = "NOTIFICATION_UNAVAILABLE_OR_SESSION_CHANGED"
		} else if err := onStart(); err != nil {
			state = "failed"
			result.Error = "JOURNAL_UNAVAILABLE"
		} else if !time.Now().Before(next.Expires) {
			state = "expired"
			result.Error = "DEADLINE_EXPIRED: notification did not start"
		} else {
			result, state = r.sendNotification(ctx, next)
		}
	} else if next.Request.Operation == "agent.update" {
		status := r.updaterStatus()
		if ctx.Err() != nil || status == nil || !status.Available {
			state = "failed"
			result.Error = "UPDATER_UNAVAILABLE"
		} else if err := onStart(); err != nil {
			state = "failed"
			result.Error = "journal unavailable"
		} else {
			result.Encoding = "raw-bytes"
			result.Stdout = []byte("Update check requested; see updater status for outcome.")
		}
	} else if r.config.Route == "adb" {
		result, state = executeADB(ctx, r.config, next.Request, onStart, onProgress)
	} else if next.Request.Operation == "exec" {
		result, state = execute(ctx, next.Request, onStart, onProgress)
	} else if ctx.Err() != nil {
		result = protocol.Result{Encoding: "raw-bytes", Termination: "prevented before filesystem operation"}
		state = "cancelled"
		if ctx.Err() == context.DeadlineExceeded {
			state = "timed_out"
		}
	} else if err := onStart(); err != nil {
		result = protocol.Result{Encoding: "raw-bytes", Error: "journal unavailable before filesystem operation", Termination: "prevented before filesystem operation"}
		state = "failed"
	} else {
		result = fileOperation(next.Request)
		if result.Error != "" {
			state = "failed"
		}
	}
	cancel()
	r.mu.Lock()
	j := r.jobs[next.ID]
	j.State = state
	j.Result = result
	if state != "outcome_unknown" {
		j.FinishedAt = time.Now().UTC()
	}
	delete(r.running, next.ID)
	delete(r.notificationJobs, next.ID)
	r.saveLocked(j) // Persistence failures are delivered through r.fatal.
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}
