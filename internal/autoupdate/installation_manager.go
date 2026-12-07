package autoupdate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/updatecontrol"
)

// runInstallation is a separate OS service from the supervisor and broker it
// can replace. It has no command executor, inbound listener or automatic mode.
func runInstallation(ctx context.Context, c Config) error {
	c.installationManager = true
	unlock, err := lock(filepath.Join(c.StateDir, "installation.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	v, err := openInstallation(ctx, c)
	if err != nil {
		return err
	}
	if err = Preflight(ctx, c); err != nil {
		return err
	}
	local := c.Installation.ControllerInbox
	statusFile, signalFile := updatecontrol.StatusPath(c.controlDir()), updatecontrol.SignalPath(c.controlDir())
	if local != "" {
		statusFile, signalFile = updatecontrol.ControllerStatusPath(local, ""), updatecontrol.ControllerSignalPath(local)
		for _, p := range []string{filepath.Dir(statusFile), filepath.Dir(signalFile)} {
			canon, e := filepath.EvalSymlinks(p)
			if e != nil || !samePath(canon, p) {
				return errors.New("provision the protected controller requests and public receipt directories first")
			}
		}
	}
	for _, service := range v.services {
		if _, err := service.validate(ctx); err != nil {
			return err
		}
	}
	history, err := c.recoverAttempts()
	if err != nil {
		return err
	}
	if id, result, e := v.recover(ctx); e != nil {
		return e
	} else if id != "" {
		history.Last = &protocol.UpdaterStatus{State: "ready", Result: result, AttemptID: id, CheckedAt: time.Now().UTC()}
		if result == "failed" {
			history.Last.ErrorCode = "UPDATE_FAILED"
		}
		if err = c.saveAttempts(history); err != nil {
			return err
		}
		if err = v.acknowledge(id, result); err != nil {
			return err
		}
	}
	v.pruneCache()
	status := protocol.UpdaterStatus{State: "ready", Available: true, ManualOnly: true, Installation: true}
	if history.Last != nil {
		status = *history.Last
		status.Available = true
		status.ManualOnly = true
		status.Installation = true
	}
	var mu sync.Mutex
	publish := func() error {
		status.Updated = time.Now().UTC()
		// Forward only the bounded health vocabulary from the co-managed
		// supervisor. Its availability is distinct from the manager's own.
		status.Health = nil
		if local == "" {
			if b, e := os.ReadFile(updatecontrol.StatusPath(c.endpoint.StateDir)); e == nil && len(b) < 8192 {
				var childStatus protocol.UpdaterStatus
				if json.Unmarshal(b, &childStatus) == nil && time.Since(childStatus.Updated) >= 0 && time.Since(childStatus.Updated) < 20*time.Second {
					status.Health = protocol.SafeSupervisorHealth(childStatus.Health)
				}
			}
		}
		if status.AttemptID != "" && local != "" {
			if e := writeJSON(updatecontrol.ControllerStatusPath(local, status.AttemptID), status); e != nil {
				return e
			}
		}
		return writeJSON(statusFile, status)
	}
	if err := publish(); err != nil {
		return err
	}
	run, cancel := context.WithCancel(ctx)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait(); os.Remove(statusFile) }()
	if local == "" {
		workers.Add(1)
		go func() { defer workers.Done(); c.controlLoop(run) }()
	}
	failures := make(chan error, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-run.Done():
				return
			case <-t.C:
				mu.Lock()
				e := publish()
				mu.Unlock()
				if e != nil {
					select {
					case failures <- e:
					default:
					}
					cancel()
					return
				}
			}
		}
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case e := <-failures:
			return e
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			path := signalFile
			b, e := readInstallSignal(path)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return e
			}
			var signal updatecontrol.Signal
			now := time.Now()
			if len(b) > 1024 || json.Unmarshal(b, &signal) != nil || !validAttemptID(signal.JobID) || !now.Before(signal.Expires) || signal.Expires.After(now.Add(time.Minute)) || signal.Recover {
				if e = os.Remove(path); e != nil {
					return e
				}
				continue
			}
			if local != "" {
				if _, e := updatecontrol.ControllerStatus(local, signal.JobID); e == nil {
					if e = os.Remove(path); e != nil {
						return e
					}
					continue
				} else if !os.IsNotExist(e) {
					return e
				}
			}
			if !history.consume(signal, now) {
				if e = os.Remove(path); e != nil {
					return e
				}
				continue
			}
			if e = c.saveAttempts(history); e != nil {
				return e
			}
			if e = os.Remove(path); e != nil {
				return e
			}
			mu.Lock()
			status = protocol.UpdaterStatus{State: "checking", AttemptID: signal.JobID, ManualOnly: true, Installation: true}
			e = publish()
			mu.Unlock()
			if e != nil {
				return e
			}
			progress := func(p protocol.UpdateProgress) { mu.Lock(); defer mu.Unlock(); status.Progress = &p }
			changed, applyErr := v.apply(run, signal.JobID, progress)
			if run.Err() != nil {
				return run.Err()
			}
			result := "up_to_date"
			if applyErr != nil {
				result = "failed"
			} else if changed {
				result = "updated"
			}
			finished := protocol.UpdaterStatus{State: "ready", Available: true, ManualOnly: true, Installation: true, AttemptID: signal.JobID, Result: result, CheckedAt: time.Now().UTC(), ErrorCode: updateErrorCode(applyErr)}
			// An unresolved swap is not a failed-and-finished update.
			if data, err := os.ReadFile(v.pending()); err == nil {
				var tx installationTransaction
				if json.Unmarshal(data, &tx) != nil || tx.Attempt != signal.JobID || tx.Result != result {
					return errors.New("installation transaction requires verified recovery")
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			history.Last = &finished
			if e = c.saveAttempts(history); e != nil {
				return e
			}
			if e = v.acknowledge(signal.JobID, result); e != nil {
				return e
			}
			mu.Lock()
			status = finished
			e = publish()
			mu.Unlock()
			if e != nil {
				return e
			}
		}
	}
}

func readInstallSignal(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := filepath.Base(path)
	st, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1024 {
		return nil, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1025))
}
