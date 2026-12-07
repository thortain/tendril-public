//go:build linux && !android

package notify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
	"html"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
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

type activeSession struct {
	uid  uint32
	path dbus.ObjectPath
}

func activeUID() (activeSession, error) {
	c, e := dbus.ConnectSystemBus()
	if e != nil {
		return activeSession{}, e
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var ss []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if e = c.Object("org.freedesktop.login1", "/org/freedesktop/login1").CallWithContext(ctx, "org.freedesktop.login1.Manager.ListSessions", 0).Store(&ss); e != nil {
		return activeSession{}, e
	}
	var uid uint32
	var path dbus.ObjectPath
	found := false
	for _, s := range ss {
		o := c.Object("org.freedesktop.login1", s.Path)
		var a dbus.Variant
		e := o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.login1.Session", "Active").Store(&a)
		if e != nil || a.Value() != true {
			continue
		}
		var cl dbus.Variant
		e = o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.login1.Session", "Class").Store(&cl)
		if e != nil || cl.Value() != "user" {
			continue
		}
		var ty dbus.Variant
		e = o.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.login1.Session", "Type").Store(&ty)
		if e != nil || (ty.Value() != "x11" && ty.Value() != "wayland") {
			continue
		}
		if found {
			return activeSession{}, errors.New("multiple sessions")
		}
		uid = s.UID
		path = s.Path
		found = true
	}
	if !found {
		return activeSession{}, ErrNoSession
	}
	return activeSession{uid: uid, path: path}, nil
}
func runtimeDir(uid uint32) string {
	return filepath.Join("/run/user", strconv.FormatUint(uint64(uid), 10))
}
func socket(uid uint32, session string) string {
	return filepath.Join(runtimeDir(uid), "tendril-notify-"+session+".sock")
}

func peer(c *net.UnixConn) (*unix.Ucred, error) {
	r, e := c.SyscallConn()
	if e != nil {
		return nil, e
	}
	var v *unix.Ucred
	var x error
	e = r.Control(func(fd uintptr) { v, x = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if e != nil {
		return nil, e
	}
	return v, x
}
func exchange(path string, uid uint32, w wire) (reply, error) {
	var out reply
	conn, e := net.DialTimeout("unix", path, time.Second)
	if e != nil {
		return out, e
	}
	c, ok := conn.(*net.UnixConn)
	if !ok {
		conn.Close()
		return out, errors.New("invalid unix connection")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	p, e := peer(c)
	if e != nil || p.Uid != uid {
		return out, errors.New("peer mismatch")
	}
	exe, e := os.Readlink(filepath.Join("/proc", strconv.Itoa(int(p.Pid)), "exe"))
	if e != nil || filepath.Base(exe) != "tendril-tray" {
		return out, errors.New("companion process mismatch")
	}
	if e = json.NewEncoder(c).Encode(w); e != nil {
		return out, e
	}
	e = json.NewDecoder(io.LimitReader(c, 1024)).Decode(&out)
	return out, e
}
func call(w wire) (reply, error) {
	var out reply
	active, e := activeUID()
	if e != nil {
		return out, e
	}
	uid := active.uid
	entries, e := os.ReadDir(runtimeDir(uid))
	if e != nil {
		return out, e
	}
	var selected string
	var found reply
	checked := 0
	deadline := time.Now().Add(6 * time.Second)
	for _, entry := range entries {
		n := entry.Name()
		if !strings.HasPrefix(n, "tendril-notify-") || !strings.HasSuffix(n, ".sock") {
			continue
		}
		checked++
		if checked > 128 || time.Now().After(deadline) {
			return out, errors.New("companion discovery limit")
		}
		path := filepath.Join(runtimeDir(uid), n)
		probe, err := exchange(path, uid, wire{})
		if err != nil || probe.State == "session_changed" {
			continue
		}
		if selected != "" {
			return out, errors.New("multiple notification companions")
		}
		selected = path
		found = probe
	}
	if selected == "" {
		return out, errors.New("companion unavailable")
	}
	if w.ID == "" {
		return found, nil
	}
	if found.State != "ready" || found.Session != w.Session {
		return reply{State: "session_changed"}, nil
	}
	return exchange(selected, uid, w)
}

func Discover() (string, error) {
	r, e := call(wire{})
	if e != nil {
		return "", e
	}
	if r.State == "provider_unavailable" {
		return "", ErrProviderUnavailable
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
func Serve(ctx context.Context, state string) error {
	uid := os.Getuid()
	if uid < 0 || os.Getenv("XDG_RUNTIME_DIR") != runtimeDir(uint32(uid)) {
		return errors.New("noncanonical runtime")
	}
	active, e := activeUID()
	if e != nil || active.uid != uint32(uid) {
		return errors.New("inactive session")
	}
	// Bind to the tray process' own logind session, not just a reusable UID.
	system, e := dbus.ConnectSystemBus()
	if e != nil {
		return e
	}
	ctxCheck, cancelCheck := context.WithTimeout(ctx, 2*time.Second)
	var ownPath dbus.ObjectPath
	e = system.Object("org.freedesktop.login1", "/org/freedesktop/login1").CallWithContext(ctxCheck, "org.freedesktop.login1.Manager.GetSessionByPID", 0, uint32(os.Getpid())).Store(&ownPath)
	cancelCheck()
	system.Close()
	if e != nil || ownPath != active.path {
		return errors.New("tray session is not active")
	}
	boundSession := active.path
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return e
	}
	session := hex.EncodeToString(b)
	path := socket(uint32(uid), session)
	ln, e := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if e != nil {
		return e
	}
	// The listener removes only its own pathname on normal close. A killed tray
	// may leave a stale socket; discovery never unlinks another process path.
	// Discovery caps matching paths at 128 and then fails closed for cleanup.
	defer ln.Close()
	if e = os.Chmod(path, 0600); e != nil {
		return e
	}
	bus, e := dbus.ConnectSessionBus()
	if e != nil {
		return e
	}
	defer bus.Close()
	var mu sync.Mutex
	var last time.Time
	go func() { <-ctx.Done(); ln.Close() }()
	for {
		c, e := ln.AcceptUnix()
		if e != nil {
			if ctx.Err() != nil {
				return nil
			}
			return e
		}
		go func() {
			defer c.Close()
			c.SetDeadline(time.Now().Add(5 * time.Second))
			p, e := peer(c)
			if e != nil || (p.Uid != 0 && p.Uid != uint32(uid)) {
				return
			}
			var w wire
			if json.NewDecoder(io.LimitReader(c, 4096)).Decode(&w) != nil {
				return
			}
			if w.ID == "" {
				current, err := activeUID()
				if err != nil || current.uid != uint32(uid) || current.path != boundSession {
					json.NewEncoder(c).Encode(reply{State: "session_changed"})
					return
				}
				var owner bool
				statusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
				err = bus.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").CallWithContext(statusCtx, "org.freedesktop.DBus.NameHasOwner", 0, "org.freedesktop.Notifications").Store(&owner)
				cancel()
				if err != nil || !owner {
					json.NewEncoder(c).Encode(reply{State: "provider_unavailable"})
					return
				}
				json.NewEncoder(c).Encode(reply{session, "ready"})
				return
			}
			out := reply{State: "unknown"}
			defer func() { json.NewEncoder(c).Encode(out) }()
			mu.Lock()
			defer mu.Unlock()
			current, e := activeUID()
			if e != nil || current.uid != uint32(uid) || current.path != boundSession || w.Session != session {
				out.State = "session_changed"
				return
			}
			if len(w.ID) > 128 || time.Since(last) < time.Second {
				out.State = "refused"
				return
			}
			out.State = deliver(w.Expires, func() error { return consume(state, w.ID) }, func() error {
				last = time.Now()
				callCtx, cancel := context.WithDeadline(ctx, w.Expires)
				defer cancel()
				var n uint32
				return bus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(callCtx, "org.freedesktop.Notifications.Notify", 0, "Tendril", uint32(0), "tendril", w.Title, html.EscapeString(w.Message), []string{}, map[string]dbus.Variant{}, int32(-1)).Store(&n)
			})
		}()
	}
}
