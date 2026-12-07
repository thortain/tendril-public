//go:build darwin

package endpoint

/*
#include <util.h>
#include <stdlib.h>
*/
import "C"
import (
	"errors"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openPty(cols, rows int32) (*os.File, *os.File, error) {
	ptmx, e := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if e != nil {
		return nil, nil, e
	}
	// grantpt transfers slave ownership to the calling uid; raw ioctls skip
	// it and the slave open then fails EACCES.
	if C.grantpt(C.int(ptmx.Fd())) != 0 {
		ptmx.Close()
		return nil, nil, errors.New("grantpt failed")
	}
	if C.unlockpt(C.int(ptmx.Fd())) != 0 {
		ptmx.Close()
		return nil, nil, errors.New("unlockpt failed")
	}
	name := C.GoString(C.ptsname(C.int(ptmx.Fd())))
	if name == "" {
		ptmx.Close()
		return nil, nil, errors.New("ptsname failed")
	}
	slave, e := os.OpenFile(name, os.O_RDWR, 0)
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

var _ = unsafe.Pointer(nil)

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

// Darwin has no /proc, so enumerate processes through sysctl and keep the
// groups that belong to the PTY's session but are not the shell's own group.
// An interactive shell puts `command &` in its own process group; killing only
// the shell and foreground groups leaves that job behind. A process that has
// moved to another session is outside this containment, matching Linux.
func killPtyBackgroundGroups(sessionID int) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return
	}
	groups := map[int]bool{}
	for i := range procs {
		pid := int(procs[i].Proc.P_pid)
		if pid <= 0 {
			continue
		}
		// Getsid works across sessions here; an entry that vanishes or
		// belongs to a user we cannot inspect simply drops out.
		if sid, e := unix.Getsid(pid); e != nil || sid != sessionID {
			continue
		}
		if pgid := int(procs[i].Eproc.Pgid); pgid > 0 && pgid != sessionID {
			groups[pgid] = true
		}
	}
	for pgid := range groups {
		unix.Kill(-pgid, unix.SIGKILL)
	}
}
