//go:build darwin || linux

package endpoint

import (
	"os"
	"os/exec"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// Unix backend: one master file serves both directions, classic PTY
// semantics; the openPty helper itself is per-OS (darwin/linux).

type unixPty struct {
	master   *os.File
	slave    *os.File
	cmd      *exec.Cmd
	waitOnce sync.Once
	exit     int32
}

func newPtyBackend(cols, rows int32) (ptyBackend, error) {
	master, slave, e := openPty(cols, rows)
	if e != nil {
		return nil, e
	}
	return &unixPty{master: master, slave: slave}, nil
}

func (u *unixPty) Start(shell string) error {
	cmd := exec.Command(shell)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = u.slave, u.slave, u.slave
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	// The shell becomes its own session and process-group leader with the
	// slave as its controlling terminal: classic terminal semantics, and
	// teardown can reach every foreground descendant, not just the shell.
	cmd.SysProcAttr = ptySysProcAttr(u.slave)
	if e := cmd.Start(); e != nil {
		return e
	}
	u.cmd = cmd
	u.slave.Close() // the parent copy; the child holds its own descriptors
	u.slave = nil
	return nil
}

func (u *unixPty) WriteInput(p []byte) error {
	_, e := u.master.Write(p)
	return e
}

func (u *unixPty) ReadOutput(p []byte) (int, error) { return u.master.Read(p) }

func (u *unixPty) Resize(cols, rows int32) error { return resizePty(u.master, cols, rows) }

func (u *unixPty) Kill() {
	if u.cmd == nil || u.cmd.Process == nil {
		return
	}
	killPtyBackgroundGroups(u.cmd.Process.Pid)
	// An interactive shell can put its foreground job in a separate process
	// group. Kill that PTY-owned group as well as the shell's group. A process
	// deliberately detaching to another session is outside this containment.
	if fg, e := unix.IoctlGetInt(int(u.master.Fd()), unix.TIOCGPGRP); e == nil && fg > 0 && fg != u.cmd.Process.Pid {
		unix.Kill(-fg, syscall.SIGKILL)
	}
	// The shell is the group leader (Setsid above), so the negative pid is
	// unambiguous: running foreground children die with their terminal,
	// exactly as they would when a real terminal hangs up. Closing the
	// master alone never signals them on BSD-derived PTYs.
	if e := unix.Kill(-u.cmd.Process.Pid, syscall.SIGKILL); e != nil {
		u.cmd.Process.Kill()
	}
}

func (u *unixPty) WaitExit() int32 {
	if u.cmd == nil {
		return -1
	}
	u.waitOnce.Do(func() {
		if e := u.cmd.Wait(); e != nil {
			u.exit = -1
			if es, ok := e.(*exec.ExitError); ok {
				u.exit = int32(es.ExitCode())
			}
		}
	})
	return u.exit
}

func (u *unixPty) Cleanup() {
	if u.slave != nil {
		u.slave.Close()
		u.slave = nil
	}
	if u.master != nil {
		u.master.Close()
	}
}
