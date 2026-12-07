//go:build linux && !android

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
	"time"
)

func systemctl(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/systemctl", args...).Output()
	return strings.TrimSpace(string(out)), err
}

func ownedEndpoint(pid, parent int, executable string) bool {
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	exe, err := os.Readlink(filepath.Join(proc, "exe"))
	if err != nil || exe != executable {
		return false
	}
	data, err := os.ReadFile(filepath.Join(proc, "status"))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "PPid:"); ok {
			return strings.TrimSpace(value) == strconv.Itoa(parent)
		}
	}
	return false
}

func (s installedService) validate(ctx context.Context) (int, error) {
	unit := s.name + ".service"
	action, err := systemctl(ctx, "show", unit, "-p", "ExecStart", "--value")
	if err != nil || !strings.Contains(action, "path="+s.binary+" ; argv[]="+s.binary+" -config "+s.config+" ;") {
		return 0, errors.New("configured systemd service action does not match the installed component")
	}
	value, err := systemctl(ctx, "show", unit, "-p", "MainPID", "--value")
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(value)
	if err != nil || pid < 0 {
		return 0, errors.New("invalid systemd service PID")
	}
	if pid == 0 {
		return 0, nil
	}
	proc := filepath.Join("/proc", value)
	binary, err := os.Readlink(filepath.Join(proc, "exe"))
	if err != nil || binary != s.binary {
		return 0, errors.New("service process executable changed")
	}
	args, err := os.ReadFile(filepath.Join(proc, "cmdline"))
	want := []byte(s.binary + "\x00-config\x00" + s.config + "\x00")
	if err != nil || !bytes.Equal(args, want) {
		return 0, errors.New("service process configuration changed")
	}
	return pid, nil
}

func (s installedService) setRunning(ctx context.Context, running bool) error {
	pid, err := s.validate(ctx)
	if err != nil || (pid != 0) == running {
		return err
	}
	verb := "stop"
	if running {
		verb = "start"
	}
	if _, err := systemctl(ctx, verb, s.name+".service"); err != nil {
		return err
	}
	pid, err = s.validate(ctx)
	if err == nil && (pid != 0) != running {
		return errors.New("service did not reach the requested state")
	}
	return err
}
