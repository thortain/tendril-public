//go:build android

package autoupdate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func ownedEndpoint(pid, parent int, exe string) bool {
	dir := filepath.Join("/proc", strconv.Itoa(pid))
	path, e := os.Readlink(filepath.Join(dir, "exe"))
	if e != nil || path != exe {
		return false
	}
	b, e := os.ReadFile(filepath.Join(dir, "status"))
	if e != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(line, "PPid:"); ok {
			return strings.TrimSpace(p) == strconv.Itoa(parent)
		}
	}
	return false
}

// Only the exact supervisor executable/configuration owned by this Termux
// UID is eligible. Other applications and ADB identities are outside scope.
func (s installedService) validate(ctx context.Context) (int, error) {
	if s.name != "tendril-endpoint" || os.Getuid() == 0 {
		return 0, errors.New("an app-owned Termux supervisor is required")
	}
	rows, e := os.ReadDir("/proc")
	if e != nil {
		return 0, e
	}
	want := []byte(s.binary + "\x00-config\x00" + s.config + "\x00")
	pid := 0
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, e := strconv.Atoi(row.Name())
		if e != nil || n <= 0 {
			continue
		}
		dir := filepath.Join("/proc", row.Name())
		stat, e := os.Stat(dir)
		if e != nil {
			continue
		}
		st, ok := stat.Sys().(*syscall.Stat_t)
		if !ok || int(st.Uid) != os.Getuid() {
			continue
		}
		path, e := os.Readlink(filepath.Join(dir, "exe"))
		if e != nil || path != s.binary {
			continue
		}
		b, e := os.ReadFile(filepath.Join(dir, "cmdline"))
		if e != nil {
			return 0, e
		}
		if !bytes.Equal(b, want) {
			continue
		}
		if pid != 0 {
			return 0, errors.New("ambiguous Termux supervisor identity")
		}
		pid = n
	}
	return pid, nil
}
func (s installedService) setRunning(ctx context.Context, running bool) error {
	pid, e := s.validate(ctx)
	if e != nil || (pid != 0) == running {
		return e
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if running {
		cmd := exec.Command(s.binary, "-config", s.config)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
	} else {
		fd, err := unix.PidfdOpen(pid, 0)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		check, err := s.validate(ctx)
		if err != nil || check != pid {
			return errors.New("Termux supervisor changed before stop")
		}
		if err = unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil {
			return err
		}
	}
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			n, err := s.validate(ctx)
			if err != nil || (n != 0) == running {
				return err
			}
		}
	}
}
