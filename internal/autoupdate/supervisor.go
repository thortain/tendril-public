package autoupdate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/update"
	"github.com/thortain/tendril-public/internal/updatecontrol"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type child struct {
	cmd     *exec.Cmd
	done    chan error
	started time.Time
	cleanup func()
}
type transaction struct {
	PriorSHA     string `json:"prior_sha"`
	CandidateSHA string `json:"candidate_sha"`
}
type Status struct {
	State   string         `json:"state"`
	Updated time.Time      `json:"updated"`
	Build   buildinfo.Info `json:"build"`
	Error   string         `json:"error,omitempty"`
}

func writeJSON(path string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".update-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return replace(f.Name(), path)
}
func digest(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func copyReplace(source, target string) error {
	src, e := os.Open(source)
	if e != nil {
		return e
	}
	defer src.Close()
	f, e := os.CreateTemp(filepath.Dir(target), ".tendril-update-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0700); e == nil {
		_, e = io.Copy(f, src)
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return replace(f.Name(), target)
}
func inspect(ctx context.Context, path string) (buildinfo.Info, error) {
	var i buildinfo.Info
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-build-info")
	quiet(cmd)
	cmd.WaitDelay = time.Second
	// Small inspection output only; never include endpoint job contents.
	var out limitedBuffer
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if e := cmd.Run(); e != nil {
		return i, fmt.Errorf("build inspection failed: %w", e)
	}
	if e := json.Unmarshal(out.data, &i); e != nil {
		return i, errors.New("executable did not report valid build information")
	}
	return i, nil
}

type limitedBuffer struct{ data []byte }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > 8192 {
		return 0, errors.New("inspection output too large")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}
func (c Config) start(logFile io.Writer) (*child, error) {
	cmd := exec.Command(c.Binary, "-config", c.EndpointConfig)
	// A descendant retaining the log pipe must not block supervisor recovery.
	cmd.WaitDelay = 2 * time.Second
	quiet(cmd)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	ch := &child{cmd: cmd, done: make(chan error, 1), started: time.Now()}
	started := make(chan error, 1)
	go func() {
		// Linux Pdeathsig follows the creating OS thread. Keep it alive for the
		// child's lifetime rather than letting Go recycle that thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if e := cmd.Start(); e != nil {
			started <- e
			return
		}
		cleanup, e := contain(cmd)
		if e != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			started <- e
			return
		}
		var once sync.Once
		ch.cleanup = func() { once.Do(cleanup) }
		started <- nil
		ch.done <- cmd.Wait()
		close(ch.done)
	}()
	if e := <-started; e != nil {
		return nil, e
	}
	return ch, nil
}
func (ch *child) stop() error {
	if ch == nil {
		return nil
	}
	defer ch.cleanup()
	select {
	case <-ch.done:
		return nil
	default:
	}
	if e := ch.cmd.Process.Kill(); e != nil && !errors.Is(e, os.ErrProcessDone) {
		return e
	}
	select {
	case <-ch.done:
		return nil
	case <-time.After(10 * time.Second):
		return errors.New("endpoint did not stop; replacement refused")
	}
}

const reconnectIdleTimeout = time.Minute

type reconnectWatch struct {
	deadline time.Time
	total    int
	acked    int
}

func (w *reconnectWatch) observe(s presenceinfo.Status, pid int, started time.Time, expected buildinfo.Info, now time.Time) bool {
	if s.PID != pid || !s.Updated.After(started) || s.Updated.After(now) ||
		now.Sub(s.Updated) > 35*time.Second || s.Build == nil ||
		s.Build.Version != expected.Version || s.Build.Commit != expected.Commit || s.Build.Modified != expected.Modified {
		return false
	}
	if s.State == "Connected" {
		return true
	}
	p := s.Replay
	if s.State == "Connecting" && p != nil && p.Acknowledged > w.acked && p.Acknowledged <= p.Total &&
		(w.total == 0 || p.Total == w.total) && s.Updated.Add(reconnectIdleTimeout).After(w.deadline) {
		// A repeated status, a stream retry, or an increasing total cannot buy
		// time indefinitely. Only a new high-water mark in the original
		// finite workload extends the deadline; it never declares success.
		w.total, w.acked = p.Total, p.Acknowledged
		w.deadline = s.Updated.Add(reconnectIdleTimeout)
	}
	return false
}

func (c Config) healthy(ctx context.Context, ch *child, expected buildinfo.Info) error {
	w := reconnectWatch{deadline: ch.started.Add(reconnectIdleTimeout)}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch.done:
			return errors.New("endpoint exited before reconnecting")
		case <-tick.C:
			now := time.Now()
			if !now.Before(w.deadline) {
				return errors.New("endpoint did not report a fresh, matching connected identity before reconnect progress stopped")
			}
			s := presenceinfo.Read(c.endpoint.PresenceFile)
			if w.observe(s, ch.cmd.Process.Pid, ch.started, expected, now) {
				return nil
			}
		}
	}
}
func (c Config) drain(ctx context.Context, ch *child) error {
	nonce := make([]byte, 16)
	if _, e := rand.Read(nonce); e != nil {
		return e
	}
	req := updatecontrol.Request{Nonce: hex.EncodeToString(nonce), Expires: time.Now().Add(90 * time.Second)}
	if e := writeJSON(updatecontrol.RequestPath(c.endpoint.StateDir), req); e != nil {
		return e
	}
	timer := time.NewTimer(60 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch.done:
			return errors.New("endpoint exited before acknowledging drain")
		case <-timer.C:
			return errors.New("update deferred: endpoint busy, disconnected, uncertain, or drain protocol unavailable")
		case <-tick.C:
			var ready updatecontrol.Ready
			b, e := os.ReadFile(updatecontrol.ReadyPath(c.endpoint.StateDir))
			if e == nil && len(b) < 1024 && json.Unmarshal(b, &ready) == nil && ready.Nonce == req.Nonce && ready.PID == ch.cmd.Process.Pid && time.Since(ready.Updated) >= 0 && time.Since(ready.Updated) < 10*time.Second {
				return nil
			}
		}
	}
}
func (c Config) pendingPath() string { return filepath.Join(c.StateDir, "pending.json") }
func (c Config) backupPath() string  { return filepath.Join(c.StateDir, "rollback") }
func (c Config) recover() error {
	b, e := os.ReadFile(c.pendingPath())
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	var tx transaction
	if len(b) > 4096 || json.Unmarshal(b, &tx) != nil || !validDigest(tx.PriorSHA) || !validDigest(tx.CandidateSHA) {
		return errors.New("invalid update recovery journal")
	}
	got, e := digest(c.backupPath())
	if e != nil || got != tx.PriorSHA {
		return errors.New("rollback bytes do not match recovery journal; refusing replacement")
	}
	if e = copyReplace(c.backupPath(), c.Binary); e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(c.StateDir, "rejected.sha256"), []byte(tx.CandidateSHA), 0600); e != nil {
		return e
	}
	return os.Remove(c.pendingPath())
}
func (c Config) check(ctx context.Context, ch **child, logFile io.Writer) (err error) {
	return c.checkMode(ctx, ch, logFile, false)
}
func (c Config) checkMode(ctx context.Context, ch **child, logFile io.Writer, recovery bool) (err error) {
	return c.checkProgress(ctx, ch, logFile, recovery, nil)
}
func (c Config) checkProgress(ctx context.Context, ch **child, logFile io.Writer, recovery bool, report func(protocol.UpdateProgress)) (err error) {
	stage := func(name string) {
		if report != nil {
			report(protocol.UpdateProgress{Stage: name})
		}
	}
	stage("checking")
	current, e := inspect(ctx, c.Binary)
	if e != nil {
		return e
	}
	candidate, m, e := c.stageProgress(ctx, current, report)
	if e != nil {
		return e
	}
	if candidate == "" {
		return nil
	}
	defer os.Remove(candidate)
	defer os.Remove(updatecontrol.RequestPath(c.endpoint.StateDir))
	stage("waiting")
	if recovery {
		if !c.AllowStalledRecovery || !c.recoveryAdvertised() || presenceinfo.Read(c.endpoint.PresenceFile).PID != (*ch).cmd.Process.Pid {
			return errors.New("UPDATE_RECOVERY_BLOCKED")
		}
		resume, freezeErr := freezeRecovery(*ch)
		if freezeErr != nil {
			return freezeErr
		}
		defer resume()
		if e = c.recoveryJournalSafe(); e != nil {
			return e
		}
	} else if e = c.drain(ctx, *ch); e != nil {
		return e
	}
	// Save and sync the independent rollback before stopping the idle endpoint.
	prior, e := digest(c.Binary)
	if e != nil {
		return e
	}
	if e = copyReplace(c.Binary, c.backupPath()); e != nil {
		return e
	}
	a, _ := m.PickArtifact(current.OS, current.Arch)
	if e = writeJSON(c.pendingPath(), transaction{PriorSHA: prior, CandidateSHA: a.SHA256}); e != nil {
		return e
	}
	stage("installing")
	if e = (*ch).stop(); e != nil {
		return e
	}
	if recovery {
		unlock, lockErr := lock(filepath.Join(c.endpoint.StateDir, "endpoint.lock"))
		if lockErr != nil {
			return lockErr
		}
		e = c.recoveryJournalSafe()
		unlock()
		if e != nil {
			return e
		}
	}
	installed := false
	if e = copyReplace(candidate, c.Binary); e == nil {
		_ = os.Remove(updatecontrol.RequestPath(c.endpoint.StateDir))
		var next *child
		next, e = c.start(logFile)
		if e == nil {
			*ch = next
			stage("reconnecting")
			expected := buildinfo.Info{Version: m.Version, Commit: m.SourceCommit}
			e = c.healthy(ctx, next, expected)
			installed = e == nil
		}
	}
	if installed {
		if e = os.Remove(c.pendingPath()); e != nil {
			return e
		}
		return nil
	}
	failure := e
	stage("rolling_back")
	if stopErr := (*ch).stop(); stopErr != nil {
		return stopErr
	}
	if e = c.recover(); e != nil {
		return fmt.Errorf("candidate failed and rollback needs attention: %w", e)
	}
	_ = os.Remove(updatecontrol.RequestPath(c.endpoint.StateDir))
	restored, e := c.start(logFile)
	if e != nil {
		return e
	}
	*ch = restored
	if e = c.healthy(ctx, restored, current); e != nil {
		return fmt.Errorf("prior binary restored, reconnect unverified: %w", e)
	}
	return fmt.Errorf("candidate failed; prior binary restored and reconnected: %w", failure)
}
func (c Config) report(ctx context.Context, state string, err error) {
	info, _ := inspect(ctx, c.Binary)
	s := Status{State: state, Updated: time.Now().UTC(), Build: info}
	if err != nil {
		s.Error = err.Error()
	}
	if e := writeJSON(filepath.Join(c.StateDir, "status.json"), s); e != nil {
		log.Print("updater status unavailable")
	}
}
func Run(ctx context.Context, c Config) error {
	if c.Installation != nil {
		return runInstallation(ctx, c)
	}
	unlock, e := lock(filepath.Join(c.StateDir, "updater.lock"))
	if e != nil {
		return e
	}
	defer unlock()
	logPath := filepath.Join(c.StateDir, "endpoint.log")
	f, e := openEndpointLog(logPath, 200<<20)
	if e != nil {
		return e
	}
	defer f.Close()
	if e = c.recover(); e != nil {
		return e
	}
	_ = os.Remove(updatecontrol.RequestPath(c.endpoint.StateDir))
	ch, e := c.start(f)
	if e != nil {
		return e
	}
	defer func() { _ = ch.stop() }()
	readyMessage := "Automatic updates enabled"
	if c.ManualOnly {
		readyMessage = "Waiting for an operator update request"
	}
	c.report(ctx, readyMessage, nil)
	attempts, err := c.recoverAttempts()
	if err != nil {
		return err
	}
	var statusMu sync.Mutex
	status := protocol.UpdaterStatus{Available: true, State: "ready", ManualOnly: c.ManualOnly}
	if attempts.Last != nil {
		status = *attempts.Last
		status.Available = true
		status.State = "ready"
	}
	health := protocol.SupervisorHealth{State: "starting"}
	// A single durable summary survives supervisor/service restarts; never keep
	// an unbounded event log or include arbitrary process output here.
	if b, err := os.ReadFile(filepath.Join(c.StateDir, "recovery.json")); err == nil && len(b) < 4096 {
		var old protocol.SupervisorHealth
		if json.Unmarshal(b, &old) == nil && protocol.SafeSupervisorHealth(&old) != nil {
			health.Attempts, health.Reason, health.LastRecovery = old.Attempts, old.Reason, old.LastRecovery
		}
	}
	status.Health = &health
	var watch livenessWatch
	var retry restartBackoff
	setHealth := func(state, reason string, next time.Time, recovery bool) error {
		statusMu.Lock()
		health.State, health.NextRetry = state, next
		if reason != "" {
			health.Reason = reason
		}
		if recovery {
			health.Attempts++
			health.LastRecovery = time.Now().UTC()
		}
		snapshot := health
		statusMu.Unlock()
		if recovery {
			return writeJSON(filepath.Join(c.StateDir, "recovery.json"), snapshot)
		}
		return nil
	}
	heartbeat := func() {
		statusMu.Lock()
		defer statusMu.Unlock()
		status.Updated = time.Now().UTC()
		status.ManualOnly = c.ManualOnly
		status.RecoveryReady = c.SupervisorControl && c.AllowStalledRecovery && status.State == "ready" && c.recoveryAdvertised()
		_ = writeJSON(updatecontrol.StatusPath(c.endpoint.StateDir), status)
	}
	reportProgress := func(p protocol.UpdateProgress) {
		statusMu.Lock()
		status.Progress = &p
		statusMu.Unlock()
		heartbeat()
	}
	heartbeat()
	heartbeatCtx, heartbeatCancel := context.WithCancel(ctx)
	controlDone := make(chan struct{})
	go func() {
		defer close(controlDone)
		if c.SupervisorControl {
			c.controlLoop(heartbeatCtx)
		}
	}()
	heartbeatDone := make(chan struct{})
	defer func() {
		heartbeatCancel()
		<-controlDone
		<-heartbeatDone
		_ = os.Remove(updatecontrol.StatusPath(c.endpoint.StateDir))
	}()
	go func() {
		defer close(heartbeatDone)
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case <-t.C:
				heartbeat()
			}
		}
	}()
	signalTick := time.NewTicker(time.Second)
	defer signalTick.Stop()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ch.done:
			ch.cleanup()
			reason := "process_exit"
			if health.State == "unresponsive" {
				reason = "heartbeat_stalled"
			}
			for {
				delay := retry.next()
				if e = setHealth("backoff", reason, time.Now().UTC().Add(delay), true); e != nil {
					return e
				}
				heartbeat()
				c.report(ctx, "Endpoint recovery waiting to retry", nil)
				if !waitRecovery(ctx, delay) {
					return nil
				}
				// Retain the old child until launch succeeds so deferred cleanup
				// remains valid if shutdown or another launch failure occurs.
				next, startErr := c.start(f)
				if startErr == nil {
					ch = next
					_ = setHealth("starting", "", time.Time{}, false)
					break
				}
				reason = "start_failed"
			}
		case <-signalTick.C:
			state, stalled := watch.observe(presenceinfo.Read(c.endpoint.PresenceFile), ch.cmd.Process.Pid, ch.started, time.Now())
			_ = setHealth(state, "", time.Time{}, false)
			if stalled {
				// An unresponsive endpoint is treated as a crash, not as a normal
				// update drain. Its process tree stops; unfinished journal entries
				// become outcome_unknown on restart, never a second execution.
				if e := ch.stop(); e != nil {
					return e
				}
				continue
			}
			if !watch.stableSince.IsZero() && time.Since(watch.last) <= 35*time.Second && time.Since(watch.stableSince) >= stableRecoveryWindow {
				retry.failures = 0
			}
			b, readErr := os.ReadFile(updatecontrol.SignalPath(c.endpoint.StateDir))
			if readErr != nil {
				continue
			}
			var signal updatecontrol.Signal
			if len(b) > 1024 || json.Unmarshal(b, &signal) != nil || protocol.SafeUpdaterStatus(&protocol.UpdaterStatus{State: "checking", AttemptID: signal.JobID}) == nil || signal.JobID == "" || !time.Now().Before(signal.Expires) || signal.Expires.After(time.Now().Add(3*time.Minute)) {
				_ = os.Remove(updatecontrol.SignalPath(c.endpoint.StateDir))
				continue
			}
			if !attempts.consume(signal, time.Now()) {
				_ = os.Remove(updatecontrol.SignalPath(c.endpoint.StateDir))
				continue
			}
			if err := c.saveAttempts(attempts); err != nil {
				return err
			}
			_ = os.Remove(updatecontrol.SignalPath(c.endpoint.StateDir))
			statusMu.Lock()
			status.Available = false
			status.State = "checking"
			status.AttemptID = signal.JobID
			status.Result = ""
			status.Progress = nil
			status.ErrorCode = ""
			status.CheckedAt = time.Time{}
			statusMu.Unlock()
			heartbeat()
			before, beforeErr := inspect(ctx, c.Binary)
			e = c.checkProgress(ctx, &ch, f, signal.Recover, reportProgress)
			if _, pendingErr := os.Stat(c.pendingPath()); pendingErr == nil {
				return fmt.Errorf("incomplete update retained for independent recovery: %w", e)
			}
			statusMu.Lock()
			status.Available = true
			status.State = "ready"
			status.Progress = nil
			status.CheckedAt = time.Now().UTC()
			status.Result = "failed"
			status.ErrorCode = updateErrorCode(e)
			if e == nil && beforeErr == nil {
				after, inspectErr := inspect(ctx, c.Binary)
				if inspectErr == nil {
					status.Result = "up_to_date"
					if before.Version != after.Version || before.Commit != after.Commit {
						status.Result = "updated"
					}
				}
			}
			saved := status
			statusMu.Unlock()
			attempts.Last = &saved
			if err := c.saveAttempts(attempts); err != nil {
				return err
			}
			heartbeat()
			c.report(ctx, readyMessage, e)
			timer.Reset(c.interval())
		case <-timer.C:
			if c.ManualOnly {
				timer.Reset(c.interval())
				continue
			}
			statusMu.Lock()
			status.Available = false
			status.State = "checking"
			status.AttemptID = ""
			status.Result = ""
			status.Progress = nil
			statusMu.Unlock()
			heartbeat()
			before, beforeErr := inspect(ctx, c.Binary)
			e = c.checkProgress(ctx, &ch, f, false, reportProgress)
			if _, pendingErr := os.Stat(c.pendingPath()); pendingErr == nil {
				return fmt.Errorf("incomplete update retained for independent recovery: %w", e)
			}
			state := "Automatic updates enabled"
			if e != nil {
				state = "Update deferred"
				log.Printf("automatic update: %v", e)
			}
			c.report(ctx, state, e)
			statusMu.Lock()
			status.Available = true
			status.State = "ready"
			status.Progress = nil
			status.ErrorCode = updateErrorCode(e)
			if status.AttemptID == "" {
				status.CheckedAt = time.Now().UTC()
				status.Result = "failed"
				if e == nil && beforeErr == nil {
					after, inspectErr := inspect(ctx, c.Binary)
					if inspectErr == nil {
						status.Result = "up_to_date"
						if before.Version != after.Version || before.Commit != after.Commit {
							status.Result = "updated"
						}
					}
				}
			}
			statusMu.Unlock()
			heartbeat()
			timer.Reset(c.interval())
		}
	}
}

func updateErrorCode(err error) string {
	if err == nil {
		return ""
	}
	if strings.Contains(err.Error(), "UPDATE_EXPIRED") {
		return "UPDATE_EXPIRED"
	}
	if strings.Contains(err.Error(), "UPDATE_RECOVERY_BLOCKED") {
		return "UPDATE_RECOVERY_BLOCKED"
	}
	if strings.Contains(err.Error(), "update deferred") || strings.Contains(err.Error(), "UPDATE_BUSY") {
		return "UPDATE_BUSY"
	}
	return "UPDATE_FAILED"
}

func validDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Preflight is non-disruptive; it does not fetch or install a release.
func Preflight(ctx context.Context, c Config) error {
	if _, err := update.LoadKeyFile(c.PublicKey, false); err != nil {
		return err
	}
	info, err := inspect(ctx, c.Binary)
	if err != nil {
		return err
	}
	if !info.Known || info.Modified {
		return errors.New("bootstrap a clean, source-identified endpoint before enabling automatic updates")
	}
	if c.Installation != nil {
		v, err := openInstallation(ctx, c)
		if err != nil {
			return err
		}
		for _, svc := range v.services {
			if _, err = svc.validate(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// Prepare leaves a bounded drain request for an explicit service-action change.
// The caller must act before its expiry; a failed preparation removes the request.
func Prepare(ctx context.Context, c Config) error {
	if err := Preflight(ctx, c); err != nil {
		return err
	}
	s := presenceinfo.Read(c.endpoint.PresenceFile)
	if s.State != "Connected" || s.PID <= 0 {
		return errors.New("a fresh Connected endpoint report is required before changing supervision")
	}
	process, err := os.FindProcess(s.PID)
	if err != nil {
		return err
	}
	defer process.Release()
	ch := &child{cmd: &exec.Cmd{Process: process}, done: make(chan error)}
	if err = c.drain(ctx, ch); err != nil {
		_ = os.Remove(updatecontrol.RequestPath(c.endpoint.StateDir))
		return err
	}
	return nil
}
