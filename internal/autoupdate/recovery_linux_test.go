//go:build linux && !android

package autoupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestFreezeRecoveryRefusesLiveChildrenAndResumes(t *testing.T) {
	for _, withChild := range []bool{false, true} {
		t.Run(strconv.FormatBool(withChild), func(t *testing.T) {
			cmd := exec.Command("/bin/sleep", "30")
			if withChild {
				cmd = exec.Command("/bin/sh", "-c", "sleep 30 & wait")
			}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() }()
			if withChild {
				until := time.Now().Add(2 * time.Second)
				for {
					b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid), "task", strconv.Itoa(cmd.Process.Pid), "children"))
					if err != nil {
						t.Fatal(err)
					}
					if len(strings.TrimSpace(string(b))) > 0 {
						break
					}
					if time.Now().After(until) {
						t.Fatal("child fixture did not start")
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			resume, err := freezeRecovery(&child{cmd: cmd})
			if (err != nil) != withChild {
				t.Fatalf("unsafe freeze decision: %v", err)
			}
			resume()
			until := time.Now().Add(2 * time.Second)
			for {
				b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid), "status"))
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(b), "State:\tT") {
					break
				}
				if time.Now().After(until) {
					t.Fatal("owned process left stopped")
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
