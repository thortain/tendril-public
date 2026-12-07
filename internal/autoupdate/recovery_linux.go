//go:build linux && !android

package autoupdate

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func freezeRecovery(ch *child) (func(), error) {
	noop := func() {}
	if ch == nil || ch.cmd.Process == nil {
		return noop, errors.New("UPDATE_RECOVERY_BLOCKED")
	}
	pid := ch.cmd.Process.Pid
	if e := ch.cmd.Process.Signal(syscall.SIGSTOP); e != nil {
		return noop, e
	}
	resume := func() { _ = ch.cmd.Process.Signal(syscall.SIGCONT) }
	base := filepath.Join("/proc", strconv.Itoa(pid))
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		b, e := os.ReadFile(filepath.Join(base, "status"))
		if e != nil {
			resume()
			return noop, e
		}
		if strings.Contains(string(b), "State:\tT") {
			tasks, e := os.ReadDir(filepath.Join(base, "task"))
			if e != nil {
				resume()
				return noop, e
			}
			for _, t := range tasks {
				children, e := os.ReadFile(filepath.Join(base, "task", t.Name(), "children"))
				if e != nil || strings.TrimSpace(string(children)) != "" {
					resume()
					return noop, errors.New("UPDATE_RECOVERY_BLOCKED: endpoint still owns child processes")
				}
			}
			return resume, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	resume()
	return noop, errors.New("UPDATE_RECOVERY_BLOCKED: could not freeze owned endpoint")
}
