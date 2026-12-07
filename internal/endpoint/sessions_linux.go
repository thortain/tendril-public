//go:build linux

package endpoint

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Shell job control creates additional process groups within the PTY session.
// Include background jobs as well as the foreground group, using kernel session
// identity rather than process names. Deliberately detached sessions are outside
// this boundary, as they are for normal endpoint process-group containment.
func killPtyBackgroundGroups(sessionID int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	groups := map[int]bool{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		sid, err := unix.Getsid(pid)
		if err != nil || sid != sessionID {
			continue
		}
		pgid, err := unix.Getpgid(pid)
		if err == nil && pgid > 0 && pgid != sessionID {
			groups[pgid] = true
		}
	}
	for pgid := range groups {
		unix.Kill(-pgid, unix.SIGKILL)
	}
}

func openPty(cols, rows int32) (*os.File, *os.File, error) {
	ptmx, e := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if e != nil {
		return nil, nil, e
	}
	var n uint32
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), uintptr(unix.TIOCGPTN), uintptr(unsafe.Pointer(&n))); errno != 0 {
		ptmx.Close()
		return nil, nil, fmt.Errorf("TIOCGPTN: %w", errno)
	}
	unlocked := 0
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), uintptr(unix.TIOCSPTLCK), uintptr(unsafe.Pointer(&unlocked))); errno != 0 {
		ptmx.Close()
		return nil, nil, fmt.Errorf("TIOCSPTLCK: %w", errno)
	}
	slave, e := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if e != nil {
		ptmx.Close()
		return nil, nil, e
	}
	if e := resizePty(ptmx, cols, rows); e != nil {
		ptmx.Close()
		slave.Close()
		return nil, nil, e
	}
	return ptmx, slave, nil
}

func resizePty(master *os.File, cols, rows int32) error {
	return unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
}

func ptySysProcAttr(slave *os.File) *syscall.SysProcAttr {
	// Ctty indexes the child's descriptor table: stdin is the slave, so 0 is
	// the controlling terminal once Setsid detaches the parent session.
	return &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
}

func defaultShell() string {
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/sh"
}
