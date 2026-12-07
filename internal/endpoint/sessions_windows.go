//go:build windows

package endpoint

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ConPTY backend: the pseudo console consumes the read end of an input
// pipe and writes to the write end of an output pipe; the endpoint keeps
// the opposite ends. The child process receives the pseudo console via
// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE.

const procThreadAttributePseudoConsole = 0x00020016

var procUpdateProcThreadAttribute = windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")

type conPty struct {
	hpc                      windows.Handle
	inWrite                  windows.Handle // endpoint writes here
	outRead                  windows.Handle // endpoint reads terminal output from here
	inRead                   windows.Handle
	outWrite                 windows.Handle
	proc                     windows.Handle
	job                      windows.Handle // every started shell is contained before execution
	done                     chan struct{}
	exit                     int32
	cols                     int32
	rows                     int32
	mu                       sync.Mutex
	writes                   sync.WaitGroup
	consoleOnce, cleanupOnce sync.Once
	closingConsole, closing  bool
	stopOutput               chan struct{}
	output                   chan []byte
	readerDone               chan struct{}
	readMu                   sync.Mutex
	pending                  []byte
}

func newPtyBackend(cols, rows int32) (ptyBackend, error) {
	var inR, inW, outR, outW windows.Handle
	// Mirrors the reference ConPTY recipe (charmbracelet/x/conpty):
	// inheritable pipe ends, spawn without handle inheritance, explicit
	// STARTF_USESTDHANDLES with null std handles, and direct file IO.
	var sa windows.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	if e := windows.CreatePipe(&inR, &inW, &sa, 0); e != nil {
		return nil, e
	}
	if e := windows.CreatePipe(&outR, &outW, &sa, 0); e != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, e
	}
	var hpc windows.Handle
	if e := windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inR, outW, 0, &hpc); e != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		windows.CloseHandle(outW)
		return nil, e
	}
	c := &conPty{hpc: hpc, inRead: inR, outWrite: outW, cols: cols, rows: rows,
		inWrite: inW, outRead: outR, done: make(chan struct{}), stopOutput: make(chan struct{}), output: make(chan []byte, 64), readerDone: make(chan struct{})}
	go c.drainOutput()
	return c, nil
}

func (c *conPty) Start(shell string) error {
	al, e := windows.NewProcThreadAttributeList(1)
	if e != nil {
		return e
	}
	defer al.Delete()
	// HPCON travels by value in the attribute list (per the ConPTY API
	// examples); taking its address produces a process that starts but
	// never connects to the pseudo console.
	r0, _, errno := procUpdateProcThreadAttribute.Call(uintptr(unsafe.Pointer(al.List())), 0, procThreadAttributePseudoConsole, uintptr(c.hpc), unsafe.Sizeof(c.hpc), 0, 0)
	if r0 == 0 {
		return fmt.Errorf("pseudoconsole attribute: %w", errno)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: al.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Null std handles with USESTDHANDLES: the child re-derives its console
	// handles from the pseudo console attribute (reference implementations
	// do exactly this).
	si.Flags = windows.STARTF_USESTDHANDLES | windows.STARTF_USESHOWWINDOW
	si.ShowWindow = windows.SW_HIDE
	cmdLine, e := windows.UTF16PtrFromString(shell)
	if e != nil {
		return e
	}
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return fmt.Errorf("create session job: %w", e)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("configure session job: %w", e)
	}
	var pi windows.ProcessInformation
	// Assign while suspended so even a shell that immediately creates children
	// cannot escape the session job. Failure leaves no uncontained live shell.
	if e = windows.CreateProcess(nil, cmdLine, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_SUSPENDED, nil, nil, &si.StartupInfo, &pi); e != nil {
		windows.CloseHandle(job)
		return fmt.Errorf("createprocess: %w (hpc=%v attrs=%v)", e, c.hpc, al.List() != nil)
	}
	defer windows.CloseHandle(pi.Thread)
	abort := func(err error) error {
		windows.TerminateProcess(pi.Process, 1)
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		windows.CloseHandle(job)
		return err
	}
	if e = windows.AssignProcessToJobObject(job, pi.Process); e != nil {
		return abort(fmt.Errorf("contain session before execution: %w", e))
	}
	count, e := windows.ResumeThread(pi.Thread)
	if e != nil {
		return abort(fmt.Errorf("resume session: %w", e))
	}
	if count != 1 {
		return abort(errors.New("unexpected initial session suspension count"))
	}
	c.proc, c.job = pi.Process, job
	// Release our copies so the output reader can observe EOF when ConPTY
	// closes its writer. The console retains its own copies.
	windows.CloseHandle(c.inRead)
	windows.CloseHandle(c.outWrite)
	c.inRead, c.outWrite = 0, 0
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		var code uint32
		if e := windows.GetExitCodeProcess(pi.Process, &code); e == nil {
			c.exit = int32(code)
		} else {
			c.exit = -1
		}
		close(c.done)
		// ConPTY otherwise keeps the output pipe alive after its child exits.
		// Its dedicated reader continues draining while the console closes.
		c.closeConsole()
	}()
	return nil
}

func (c *conPty) WriteInput(p []byte) error {
	c.mu.Lock()
	if c.closing || c.closingConsole {
		c.mu.Unlock()
		return errors.New("session closed")
	}
	c.writes.Add(1)
	handle := c.inWrite
	c.mu.Unlock()
	defer c.writes.Done()
	var n uint32
	return windows.WriteFile(handle, p, &n, nil)
}

func (c *conPty) ReadOutput(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if len(c.pending) == 0 {
		var ok bool
		c.pending, ok = <-c.output
		if !ok {
			return 0, io.EOF
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}

func (c *conPty) drainOutput() {
	defer close(c.readerDone)
	defer close(c.output)
	for {
		buf := make([]byte, 8192)
		var n uint32
		err := windows.ReadFile(c.outRead, buf, &n, nil)
		if n > 0 {
			select {
			case c.output <- buf[:n]:
			case <-c.stopOutput: // teardown drains without waiting for a consumer
			}
		}
		if err != nil {
			return
		}
	}
}

func (c *conPty) closeConsole() {
	c.consoleOnce.Do(func() {
		c.mu.Lock()
		c.closingConsole = true
		c.mu.Unlock()
		windows.ClosePseudoConsole(c.hpc)
	})
}

func (c *conPty) Resize(cols, rows int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.closingConsole {
		return errors.New("session closed")
	}
	return windows.ResizePseudoConsole(c.hpc, windows.Coord{X: int16(cols), Y: int16(rows)})
}

func (c *conPty) Kill() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.job != 0 {
		if err := windows.TerminateJobObject(c.job, 1); err == nil {
			return
		}
	}
	if c.proc != 0 {
		windows.TerminateProcess(c.proc, 1)
	}
}

func (c *conPty) WaitExit() int32 {
	<-c.done
	return c.exit
}

func (c *conPty) Cleanup() {
	c.cleanupOnce.Do(func() {
		c.Kill()
		c.mu.Lock()
		c.closing = true
		close(c.stopOutput)
		// Start failures also own these pipe ends.
		if c.inRead != 0 {
			windows.CloseHandle(c.inRead)
			c.inRead = 0
		}
		if c.outWrite != 0 {
			windows.CloseHandle(c.outWrite)
			c.outWrite = 0
		}
		proc := c.proc
		c.mu.Unlock()
		c.closeConsole()
		// Never close a handle under a synchronous ReadFile/WriteFile. Closing
		// ConPTY breaks its pipe ends; the dedicated reader keeps it draining.
		<-c.readerDone
		c.writes.Wait()
		if proc != 0 {
			<-c.done
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.job != 0 {
			windows.CloseHandle(c.job)
			c.job = 0
		}
		windows.CloseHandle(c.inWrite)
		windows.CloseHandle(c.outRead)
		if proc != 0 {
			windows.CloseHandle(proc)
		}
		c.inWrite, c.outRead, c.proc = 0, 0, 0
	})
}

func defaultShell() string {
	return `cmd.exe`
}
