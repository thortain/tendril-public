//go:build !windows

package endpoint

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func lockState(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
func atomicRename(old, new string) error { return os.Rename(old, new) }

// isCrossDevice reports a placement refusal because source and target live on
// different devices or filesystems.
func isCrossDevice(e error) bool { return errors.Is(e, syscall.EXDEV) }
func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func supervisionDescription() string {
	return "POSIX process group; descendants that create another session/group are outside scope"
}

func identityAccount(account, uid string) string { return account }

func openReadableFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

type unixSupervisor struct{ pid int }

func silenceChildWindow(*exec.Cmd) {}

func startSupervised(cmd *exec.Cmd) (processSupervisor, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &unixSupervisor{pid: cmd.Process.Pid}, nil
}
func (s *unixSupervisor) kill() error {
	err := syscall.Kill(-s.pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("process-group termination: %w", err)
	}
	return nil
}
func (s *unixSupervisor) stopped() bool { return errors.Is(syscall.Kill(-s.pid, 0), syscall.ESRCH) }
func (s *unixSupervisor) close()        {}
