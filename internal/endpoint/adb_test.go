package endpoint

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestADBArgumentsCannotChangeHostToolOrSerial(t *testing.T) {
	c := protocol.Config{ADBPath: "configured-adb", ADBSerial: "fixed-serial"}
	r := protocol.Request{Executable: "/system/bin/printf", Args: []string{"%s\\n", "' ; $(whoami) & \" café 😀\nline", ""}}
	built, err := adbExecutionRequest(c, r)
	if err != nil {
		t.Fatal(err)
	}
	if built.Executable != c.ADBPath || len(built.Args) != 5 || built.Args[0] != "-s" || built.Args[1] != c.ADBSerial || built.Args[2] != "shell" || built.Args[3] != "-T" {
		t.Fatal("request changed pinned ADB invocation")
	}
	want := "exec '/system/bin/printf' '%s\\n' ''\"'\"' ; $(whoami) & \" café 😀\nline' ''"
	if built.Args[4] != want {
		t.Fatalf("POSIX argument quoting changed: %q", built.Args[4])
	}
	if !strings.HasPrefix(built.Args[4], "exec '") {
		t.Fatal("remote execution was not explicit")
	}
	r.Cwd = "/data/local/tmp"
	if _, err = adbExecutionRequest(c, r); err == nil {
		t.Fatal("unsupported cwd silently ignored")
	}
	r.Cwd = ""
	r.Args = []string{"nul\x00byte"}
	if _, err = adbExecutionRequest(c, r); err == nil {
		t.Fatal("NUL argument accepted")
	}
}

// fakeADB starts a stub adb (POSIX hosts) plus the loopback ADB server probe,
// then drives adbIdentity through the binding gates AND-01 requires: the
// wrong device is refused by serial, an ambiguous selection is refused as
// offline, and an incomplete privilege probe is refused rather than
// silently defaulted.
func TestADBIdentityBindingGates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh-based stub adb; ubuntu CI and POSIX hosts cover this")
	}
	ln, e := net.Listen("tcp", "127.0.0.1:5037")
	if e != nil {
		t.Skipf("a real ADB server owns 5037 here: %v", e)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	cases := []struct {
		name    string
		canned  string
		wantErr string
	}{
		{"wrong-device", `case "$*" in *"get-state"*) echo device;; *"get-serialno"*) echo other-serial;; esac`, "DEVICE_IDENTITY_MISMATCH"},
		{"ambiguous-selection", `case "$*" in *"get-state"*) echo "error: more than one device/emulator" >&2;; esac; exit 1`, "DEVICE_OFFLINE"},
		{"incomplete-privilege-probe", `case "$*" in *"get-state"*) echo device;; *"get-serialno"*) echo fixed-serial;; *"shell"*) printf '2000\nshell\n';; esac`, "ADB_IDENTITY_UNAVAILABLE"},
		{"full-identity", `case "$*" in *"get-state"*) echo device;; *"get-serialno"*) echo fixed-serial;; *"shell"*) printf '2000\nshell\naarch64\nPixel 6\n/storage/emulated/0\n';; esac`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "adb")
			script := "#!/bin/sh\n" + tc.canned + "\n"
			if e = os.WriteFile(path, []byte(script), 0700); e != nil {
				t.Fatal(e)
			}
			c := protocol.Config{ADBPath: path, ADBSerial: "fixed-serial"}
			id, e := adbIdentity(context.Background(), c)
			if tc.wantErr == "" {
				if e != nil {
					t.Fatal(e)
				}
				if id.UID != "2000" || id.Account != "shell" || id.OS != "android" || id.Arch != "aarch64" || id.Hostname != "Pixel 6" || id.Home != "/storage/emulated/0" {
					t.Fatalf("identity not recorded exactly as probed: %+v", id)
				}
				if id.PID != 0 {
					t.Fatal("ADB route must not claim a local process identity")
				}
				return
			}
			if e == nil || !strings.Contains(e.Error(), tc.wantErr) {
				t.Fatalf("want %s, got %v", tc.wantErr, e)
			}
		})
	}
}
