package endpoint

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type capture struct {
	mu             sync.Mutex
	stdout, stderr bytes.Buffer
	total          int
	truncated      bool
}
type captureWriter struct {
	capture *capture
	stderr  bool
}

func (w captureWriter) Write(p []byte) (int, error) {
	w.capture.mu.Lock()
	defer w.capture.mu.Unlock()
	n := len(p)
	left := protocol.MaxOutput - w.capture.total
	if left < len(p) {
		p = p[:left]
		w.capture.truncated = true
	}
	if w.stderr {
		w.capture.stderr.Write(p)
	} else {
		w.capture.stdout.Write(p)
	}
	w.capture.total += len(p)
	return n, nil
}
func (c *capture) result() protocol.Result {
	c.mu.Lock()
	defer c.mu.Unlock()
	return protocol.Result{Stdout: bytes.Clone(c.stdout.Bytes()), Stderr: bytes.Clone(c.stderr.Bytes()), Encoding: "raw-bytes", Truncated: c.truncated}
}

type processSupervisor interface {
	kill() error
	stopped() bool
	close()
}

func execute(ctx context.Context, r protocol.Request, onStart func() error, progress ...func(protocol.Result) error) (protocol.Result, string) {
	empty := protocol.Result{Encoding: "raw-bytes"}
	if ctx.Err() != nil {
		empty.Termination = "prevented before process start"
		if ctx.Err() == context.DeadlineExceeded {
			return empty, "timed_out"
		}
		return empty, "cancelled"
	}
	cmd := exec.Command(r.Executable, r.Args...)
	cmd.Dir = r.Cwd
	cmd.Env = overrideEnv(os.Environ(), r.Env)
	cmd.WaitDelay = 2 * time.Second
	captured := &capture{}
	cmd.Stdout = captureWriter{captured, false}
	cmd.Stderr = captureWriter{captured, true}
	cmd.Stdin = nil
	supervisor, err := startSupervised(cmd)
	if err != nil {
		empty.Error = err.Error()
		return empty, "failed"
	}
	defer supervisor.close()
	if err = onStart(); err != nil {
		supervisor.kill()
		cmd.Wait()
		empty.Error = err.Error()
		empty.Termination = "process stopped after journal failure"
		return empty, "outcome_unknown"
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	var waitErr error
	triggered := false
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	lastBytes := 0
	lastTruncated := false
	for {
		select {
		case waitErr = <-finished:
			goto completed
		case <-tick.C:
			if len(progress) == 0 {
				continue
			}
			snapshot := captured.result()
			n := len(snapshot.Stdout) + len(snapshot.Stderr)
			if n == lastBytes && snapshot.Truncated == lastTruncated {
				continue
			}
			lastBytes, lastTruncated = n, snapshot.Truncated
			if err := progress[0](snapshot); err != nil {
				supervisor.kill()
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
				}
				result := captured.result()
				result.Error = "journal unavailable while recording progress"
				result.Termination = "unconfirmed after persistence failure"
				return result, "outcome_unknown"
			}
		case <-ctx.Done():
			// Completion that was already observed wins over a late cancellation.
			select {
			case waitErr = <-finished:
				goto completed
			default:
			}
			if !supervisor.stopped() {
				triggered = true
				supervisor.kill()
			}
			select {
			case waitErr = <-finished:
				goto completed
			case <-time.After(10 * time.Second):
				result := captured.result()
				result.Error = "termination wait exceeded deadline"
				result.Termination = "unconfirmed"
				return result, "outcome_unknown"
			}
		}
	}
completed:
	result := captured.result()
	if cmd.ProcessState != nil {
		code := cmd.ProcessState.ExitCode()
		result.ExitCode = &code
	}
	if triggered {
		if !waitStopped(supervisor) {
			result.Error = "required process termination could not be observed"
			result.Termination = "unconfirmed"
			return result, "outcome_unknown"
		}
		result.Termination = supervisionDescription() + "; observed stopped"
		if ctx.Err() == context.DeadlineExceeded {
			return result, "timed_out"
		}
		return result, "cancelled"
	}
	// Normal parent exit does not grant permission for retained descendants to
	// run indefinitely. End remaining supervised members before releasing scope.
	if !supervisor.stopped() {
		supervisor.kill()
		if !waitStopped(supervisor) {
			result.Error = "parent exited but descendant termination is unconfirmed"
			result.Termination = "unconfirmed"
			return result, "outcome_unknown"
		}
	}
	if waitErr != nil {
		result.Error = waitErr.Error()
		return result, "failed"
	}
	return result, "succeeded"
}

func waitStopped(supervisor processSupervisor) bool {
	deadline := time.Now().Add(3 * time.Second)
	for !supervisor.stopped() && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	return supervisor.stopped()
}

func overrideEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if _, set := overrides[key]; !set {
			out = append(out, entry)
		}
	}
	for key, value := range overrides {
		out = append(out, key+"="+value)
	}
	return out
}
