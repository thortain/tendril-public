//go:build windows

package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type wire struct {
	Session string
	ID      string
	Title   string
	Message string
	Expires time.Time
}
type reply struct {
	Session string
	State   string
}

func name(session uint32) string { return fmt.Sprintf(`\\.\pipe\tendril-notify-v1-%d`, session) }
func sidOf(t windows.Token) (string, error) {
	u, e := t.GetTokenUser()
	if e != nil {
		return "", e
	}
	return u.User.Sid.String(), nil
}
func processImage(pid uint32) (string, error) {
	p, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return "", e
	}
	defer windows.CloseHandle(p)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if e = windows.QueryFullProcessImageName(p, 0, &b[0], &n); e != nil {
		return "", e
	}
	return filepath.Base(windows.UTF16ToString(b[:n])), nil
}
func activeSID(session uint32) (string, error) {
	var own uint32
	if e := windows.ProcessIdToSessionId(uint32(os.Getpid()), &own); e != nil {
		return "", e
	}
	if own == session {
		return sidOf(windows.GetCurrentProcessToken())
	}
	var token windows.Token
	if e := windows.WTSQueryUserToken(session, &token); e != nil {
		return "", e
	}
	defer token.Close()
	return sidOf(token)
}
func call(w wire) (reply, error) {
	var out reply
	session := windows.WTSGetActiveConsoleSessionId()
	if session == 0xffffffff || session == 0 {
		return out, ErrNoSession
	}
	sid, e := activeSID(session)
	if e != nil {
		return out, e
	}
	n, _ := windows.UTF16PtrFromString(name(session))
	var h windows.Handle
	deadline := time.Now().Add(time.Second)
	for {
		h, e = windows.CreateFile(n, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION|windows.FILE_FLAG_OVERLAPPED, 0)
		if e == nil {
			break
		}
		if time.Now().After(deadline) {
			return out, e
		}
		time.Sleep(25 * time.Millisecond)
	}
	f := os.NewFile(uintptr(h), "notify-pipe")
	defer f.Close()
	if err := f.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return out, err
	}
	var pid, peerSession uint32
	if windows.GetNamedPipeServerProcessId(h, &pid) != nil || windows.ProcessIdToSessionId(pid, &peerSession) != nil || peerSession != session {
		return out, errors.New("session mismatch")
	}
	proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return out, e
	}
	defer windows.CloseHandle(proc)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(proc, 0, &buf[0], &size) != nil || !strings.EqualFold(filepath.Base(windows.UTF16ToString(buf[:size])), "tendril-tray.exe") {
		return out, errors.New("companion process mismatch")
	}
	var token windows.Token
	if e = windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token); e != nil {
		return out, e
	}
	defer token.Close()
	actual, e := sidOf(token)
	if e != nil || actual != sid {
		return out, errors.New("user mismatch")
	}
	done := make(chan error, 1)
	go func() {
		if e := json.NewEncoder(f).Encode(w); e != nil {
			done <- e
			return
		}
		if e := json.NewDecoder(io.LimitReader(f, 1024)).Decode(&out); e != nil {
			done <- e
			return
		}
		_, e := f.Write([]byte("\n"))
		done <- e
	}()
	select {
	case e = <-done:
		return out, e
	case <-time.After(4 * time.Second):
		return reply{}, errors.New("companion timeout")
	}
}
func Discover() (string, error) {
	r, e := call(wire{})
	if e != nil {
		return "", e
	}
	if r.State != "ready" {
		return "", errors.New("companion unavailable")
	}
	return r.Session, nil
}
func Send(session, id, title, message string, expires time.Time) (string, error) {
	r, e := call(wire{Session: session, ID: id, Title: title, Message: message, Expires: expires})
	if e != nil {
		return "unknown", e
	}
	return r.State, nil
}

var user32 = windows.NewLazySystemDLL("user32.dll")
var shell32 = windows.NewLazySystemDLL("shell32.dll")
var enumWindows = user32.NewProc("EnumWindows")
var getWindowPID = user32.NewProc("GetWindowThreadProcessId")
var getClass = user32.NewProc("GetClassNameW")
var shellNotify = shell32.NewProc("Shell_NotifyIconW")
var peekNamedPipe = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekNamedPipe")
var pipeClientSession = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetNamedPipeClientSessionId")

// Read only bytes already in the pipe, with a bounded deadline. This keeps a
// local client that connects but never completes a request from pinning the tray.
func readLine(h windows.Handle, limit int, deadline time.Time) ([]byte, error) {
	data := make([]byte, 0, limit)
	for time.Now().Before(deadline) {
		var available uint32
		ok, _, err := peekNamedPipe.Call(uintptr(h), 0, 0, 0, uintptr(unsafe.Pointer(&available)), 0)
		if ok == 0 {
			return nil, err
		}
		if available == 0 {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		remaining := limit - len(data)
		if remaining <= 0 {
			return nil, errors.New("pipe message too large")
		}
		if int(available) > remaining {
			available = uint32(remaining)
		}
		b := make([]byte, available)
		var read uint32
		if e := windows.ReadFile(h, b, &read, nil); e != nil {
			return nil, e
		}
		data = append(data, b[:read]...)
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return data[:i], nil
		}
	}
	return nil, errors.New("pipe message timed out")
}

type notificationData struct {
	Size                uint32
	Window              windows.Handle
	ID, Flags, Callback uint32
	Icon                windows.Handle
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Timeout             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	Guid                windows.GUID
	BalloonIcon         windows.Handle
}

var enumMu sync.Mutex
var enumTarget windows.Handle

// Windows retains callback thunks permanently; allocate this one once.
var enumCallback = windows.NewCallback(func(h windows.Handle, _ uintptr) uintptr {
	var got uint32
	getWindowPID.Call(uintptr(h), uintptr(unsafe.Pointer(&got)))
	if got != uint32(os.Getpid()) {
		return 1
	}
	var class [64]uint16
	getClass.Call(uintptr(h), uintptr(unsafe.Pointer(&class[0])), 64)
	if windows.UTF16ToString(class[:]) == "SystrayClass" {
		enumTarget = h
		return 0
	}
	return 1
})

func show(title, message string, expires time.Time) error {
	enumMu.Lock()
	enumTarget = 0
	enumWindows.Call(enumCallback, 0)
	hwnd := enumTarget
	enumMu.Unlock()
	if hwnd == 0 {
		return errors.New("tray window unavailable")
	}

	d := notificationData{Window: hwnd, ID: 100, Flags: 0x10 | 0x40, InfoFlags: 0x80}
	d.Size = uint32(unsafe.Sizeof(d))
	t, e := windows.UTF16FromString(title)
	if e != nil || len(t) > len(d.InfoTitle) {
		return errors.New("title invalid")
	}
	m, e := windows.UTF16FromString(message)
	if e != nil || len(m) > len(d.Info) {
		return errors.New("message invalid")
	}
	copy(d.InfoTitle[:], t)
	copy(d.Info[:], m)
	if !time.Now().Before(expires) {
		return errExpired
	}
	ok, _, err := shellNotify.Call(1, uintptr(unsafe.Pointer(&d)))
	if ok == 0 {
		return err
	}
	return nil
}
func Serve(ctx context.Context, state string) error {
	var session uint32
	if e := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); e != nil || session == 0 {
		return errors.New("no desktop session")
	}
	sid, e := sidOf(windows.GetCurrentProcessToken())
	if e != nil {
		return e
	}
	sd, e := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;" + sid + ")")
	if e != nil {
		return e
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	b := make([]byte, 16)
	if _, e = rand.Read(b); e != nil {
		return e
	}
	nonce := hex.EncodeToString(b)
	var mu sync.Mutex
	var last time.Time
	for {
		if ctx.Err() != nil {
			return nil
		}
		n, _ := windows.UTF16PtrFromString(name(session))
		h, e := windows.CreateNamedPipe(n, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE, windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0, &sa)
		if e != nil {
			return e
		}
		e = windows.ConnectNamedPipe(h, nil)
		if e != nil && e != windows.ERROR_PIPE_CONNECTED {
			windows.CloseHandle(h)
			return e
		}
		f := os.NewFile(uintptr(h), "notify-client")
		var clientPID, clientSession uint32
		if err := windows.GetNamedPipeClientProcessId(h, &clientPID); err != nil {
			log.Print("notification pipe: client PID unavailable")
			windows.DisconnectNamedPipe(h)
			f.Close()
			continue
		}
		ok, _, _ := pipeClientSession.Call(uintptr(h), uintptr(unsafe.Pointer(&clientSession)))
		if ok == 0 {
			log.Print("notification pipe: client session unavailable")
			windows.DisconnectNamedPipe(h)
			f.Close()
			continue
		}
		image, imageErr := processImage(clientPID)
		// DACL admits only this interactive user and LocalSystem. A user tray
		// cannot always query a SYSTEM process image; session 0 remains safe
		// under that ACL. Same-session clients must identify as our endpoint.
		if (clientSession != 0 && (clientSession != session || imageErr != nil || !strings.EqualFold(image, "tendril-endpoint.exe"))) || (clientSession == 0 && imageErr == nil && !strings.EqualFold(image, "tendril-endpoint.exe")) {
			log.Printf("notification pipe: client denied (session=%d image_query=%t image_match=%t)", clientSession, imageErr == nil, strings.EqualFold(image, "tendril-endpoint.exe"))
			windows.DisconnectNamedPipe(h)
			f.Close()
			continue
		}

		var w wire
		line, readErr := readLine(h, 4096, time.Now().Add(4*time.Second))
		if readErr == nil {
			e = json.Unmarshal(line, &w)
		} else {
			e = readErr
		}
		out := reply{State: "unknown"}
		if e == nil && w.ID == "" {
			out = reply{nonce, "ready"}
		} else if e == nil {
			mu.Lock()
			if windows.WTSGetActiveConsoleSessionId() != session || w.Session != nonce {
				out.State = "session_changed"
			} else if len(w.ID) > 128 || time.Since(last) < time.Second {
				out.State = "refused"
			} else {
				out.State = deliver(w.Expires, func() error { return consume(state, w.ID) }, func() error { last = time.Now(); return show(w.Title, w.Message, w.Expires) })
			}
			mu.Unlock()
		}
		if json.NewEncoder(f).Encode(out) == nil {
			_, _ = readLine(h, 16, time.Now().Add(4*time.Second))
		}
		windows.DisconnectNamedPipe(h)
		f.Close()
	}
}
