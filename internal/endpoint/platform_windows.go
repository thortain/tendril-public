//go:build windows

package endpoint

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func lockState(path string) (func(), error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}
func atomicRename(old, new string) error {
	a, err := windows.UTF16PtrFromString(old)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(new)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// isCrossDevice reports the MoveFileEx/CreateHardLink refusal when source and
// target live on different volumes.
// errorNotSameFile is Win32 ERROR_NOT_SAME_FILE (110), returned when
// CreateHardLink or MoveFileEx crosses volumes.
const errorNotSameFile = syscall.Errno(110)

func isCrossDevice(e error) bool { return errors.Is(e, errorNotSameFile) }

// File.Sync and MoveFileEx WRITE_THROUGH are used; Windows does not expose the
// same portable directory fsync primitive as Linux.
func syncDirectory(string) error { return nil }
func supervisionDescription() string {
	return "Windows Job Object assigned before thread resume; external service launches outside scope"
}

func identityAccount(account, uid string) string {
	switch uid {
	case "S-1-5-18":
		return `NT AUTHORITY\SYSTEM`
	case "S-1-5-19":
		return `NT AUTHORITY\LOCAL SERVICE`
	case "S-1-5-20":
		return `NT AUTHORITY\NETWORK SERVICE`
	}
	return account
}

func openReadableFile(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("UNSUPPORTED_FILE_TYPE: bounded reads require a regular file")
	}
	return os.Open(path)
}

type windowsSupervisor struct{ job windows.Handle }

// Background adapters also run inside interactive user sessions. Suppress a new
// console and request hidden startup for programs that create their own window.
func silenceChildWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.SysProcAttr.HideWindow = true
}

func startSupervised(cmd *exec.Cmd) (processSupervisor, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	s := &windowsSupervisor{job: job}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		s.close()
		return nil, err
	}
	// The initial thread cannot create children until job assignment succeeds.
	// os/exec closes its thread handle, so recover that specific suspended thread
	// through the documented Toolhelp API before resuming it.
	silenceChildWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err = cmd.Start(); err != nil {
		s.close()
		return nil, err
	}
	abort := func(e error) (processSupervisor, error) { cmd.Process.Kill(); cmd.Wait(); s.close(); return nil, e }
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return abort(err)
	}
	err = windows.AssignProcessToJobObject(job, process)
	windows.CloseHandle(process)
	if err != nil {
		return abort(fmt.Errorf("job assignment before execution: %w", err))
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return abort(err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != uint32(cmd.Process.Pid) {
			continue
		}
		thread, e := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if e != nil {
			return abort(e)
		}
		count, e := windows.ResumeThread(thread)
		windows.CloseHandle(thread)
		if e != nil {
			return abort(e)
		}
		if count != 1 {
			return abort(fmt.Errorf("unexpected initial thread suspension count"))
		}
		return s, nil
	}
	return abort(fmt.Errorf("could not find initial suspended process thread"))
}
func (s *windowsSupervisor) kill() error { return windows.TerminateJobObject(s.job, 1) }

type jobAccounting struct {
	TotalUserTime, TotalKernelTime, ThisPeriodTotalUserTime, ThisPeriodTotalKernelTime int64
	TotalPageFaultCount, TotalProcesses, ActiveProcesses, TotalTerminatedProcesses     uint32
}

func (s *windowsSupervisor) stopped() bool {
	var info jobAccounting
	err := windows.QueryInformationJobObject(s.job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil)
	return err == nil && info.ActiveProcesses == 0
}
func (s *windowsSupervisor) close() {
	if s.job != 0 {
		windows.CloseHandle(s.job)
		s.job = 0
	}
}
