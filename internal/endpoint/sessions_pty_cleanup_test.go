//go:build darwin || linux

package endpoint

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A background job-control group must die with its PTY. The live drill checks
// this through the endpoint; this is the fast regression. It self-checks that
// the fixture really created a separate group, because a shell without job
// control would otherwise make the assertion pass for the wrong reason.
func TestPtyKillReapsBackgroundJobGroup(t *testing.T) {
	backend, err := newPtyBackend(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	u := backend.(*unixPty)
	// /bin/sh, not the developer's interactive shell: the fixture needs POSIX
	// job-control syntax, and an interactive POSIX shell puts the background
	// job in its own process group. The assertion below proves it did.
	if err := u.Start("/bin/sh"); err != nil {
		u.Cleanup()
		t.Fatal(err)
	}
	shell := u.cmd.Process.Pid
	t.Cleanup(func() {
		u.Kill()
		u.WaitExit()
		u.Cleanup()
	})

	var mu sync.Mutex
	var seen strings.Builder
	go func() {
		buf := make([]byte, 4096)
		for {
			n, e := u.ReadOutput(buf)
			if n > 0 {
				mu.Lock()
				seen.Write(buf[:n])
				mu.Unlock()
			}
			if e != nil {
				return
			}
		}
	}()
	output := func() string {
		mu.Lock()
		defer mu.Unlock()
		return seen.String()
	}

	if err := u.WriteInput([]byte("sleep 300 & echo BGJOB-$!\n")); err != nil {
		t.Fatal(err)
	}
	marker := regexp.MustCompile(`BGJOB-(\d+)`)
	var bg int
	deadline := time.Now().Add(5 * time.Second)
	for {
		if m := marker.FindStringSubmatch(output()); m != nil {
			bg, err = strconv.Atoi(m[1])
			if err != nil {
				t.Fatalf("background pid %q: %v", m[1], err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background job marker not observed: %q", output())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pgid, e := unix.Getpgid(bg); e != nil || pgid == shell {
		t.Fatalf("fixture: background job did not leave the shell's group (pgid %d, shell %d, %v); job control is not active", pgid, shell, e)
	}

	u.Kill()
	u.WaitExit()
	for _, pid := range []int{bg, shell} {
		waitAbsent(t, pid)
	}
}

func waitAbsent(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if e := unix.Kill(pid, 0); e == unix.ESRCH {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d survived PTY teardown", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
