package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestProbeExpiredBeforeProcessStart(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = probe(self, []string{"-test.run=^$"}, -time.Nanosecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired probe must refuse execution without panicking: %v", err)
	}
}

func TestProbeUnresponsiveCandidate(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TENDRIL_TEST_PROBE_WAIT", "1")
	if _, err = probe(self, []string{"-test.run=^TestProbeWaitingHelper$"}, 500*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unresponsive probe must be reaped and report its deadline: %v", err)
	}
}

func TestProbeWaitingHelper(t *testing.T) {
	if os.Getenv("TENDRIL_TEST_PROBE_WAIT") != "1" {
		return
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// fakeBinary creates a probeable "binary" per OS. On Windows a .bat cannot
// stand in for an executable through Go's exec (batch files need cmd /c), so
// the test copies the real test binary and probes it with harmless -test
// flags: the probe machinery runs against a genuine PE image.
func fakeBinary(t *testing.T, path, version string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o755); err != nil {
		t.Fatal(err)
	}
}

// probeArgsFor returns swap probe arguments: -version everywhere, but on
// Windows the copied test binary answers a no-match test filter (exit 0,
// stable output) instead.
func probeArgsFor(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return []string{"-test.run=TestNoSuchTestSwapHarness"}
	}
	return nil
}

// exeName: Windows only treats .exe as an executable image; the running
// endpoint is always tendril-endpoint.exe there, so tests must match.
func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func probeText(t *testing.T, path string) string {
	t.Helper()
	out, err := probe(path, probeArgsFor(t), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSwapHappyAndBackup(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, exeName("agent"))
	staged := filepath.Join(dir, exeName("agent.new"))
	fakeBinary(t, oldPath, "1.0.0")
	fakeBinary(t, staged, "1.1.0")
	want := probeText(t, staged)
	res, err := Swap(oldPath, staged, want, probeArgsFor(t), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.AppliedVersion != want || res.RolledBack {
		t.Fatalf("result: %+v", res)
	}
	if runtime.GOOS != "windows" && res.PriorVersion != "1.0.0" {
		t.Fatalf("prior probe: %+v", res)
	}
	if _, err = os.Stat(res.BackupPath); err != nil {
		t.Fatal("backup of prior binary not kept:", err)
	}
	if got := probeText(t, oldPath); got != want {
		t.Fatalf("installed binary probes %q, want %q", got, want)
	}
}

func TestSwapRefusesBrokenCandidateWithoutMovingAnything(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, exeName("agent"))
	staged := filepath.Join(dir, exeName("agent.new"))
	fakeBinary(t, oldPath, "1.0.0")
	if err := os.WriteFile(staged, []byte("not even executable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Swap(oldPath, staged, "", probeArgsFor(t), 5*time.Second); err == nil || !strings.Contains(err.Error(), "refusing to install") {
		t.Fatalf("want refusal, got %v", err)
	}
	if got := probeText(t, oldPath); runtime.GOOS != "windows" && got != "1.0.0" {
		t.Fatalf("prior binary changed despite refusal (%q)", got)
	}
}

// TestSwapInstallsCandidateThatRepliesThenFails exercises the rollback path:
// the candidate answers the pre-swap version probe, but fails after the
// replacement, so the swap must restore the backup and prove it works.
// This one needs a script that can tell its first run from its later runs,
// so it is POSIX-only; on Windows the swap's rename/restore machinery still
// runs (exercised by the happy and refusal paths against real PE images),
// but the reply-then-fail candidate trick is not reproducible without a
// scriptable executable.
func TestSwapInstallsCandidateThatRepliesThenFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a script that can tell first run from later runs")
	}
	dir := t.TempDir()
	oldPath := filepath.Join(dir, exeName("agent"))
	staged := filepath.Join(dir, exeName("agent.new"))
	fakeBinary(t, oldPath, "1.0.0")
	marker := filepath.Join(dir, "seen")
	script := "#!/bin/sh\nif [ -e '" + marker + "' ]; then exit 3; fi\ntouch '" + marker + "'\necho 1.1.0\n"
	if err := os.WriteFile(staged, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Swap(oldPath, staged, "1.1.0", nil, 5*time.Second)
	if err == nil {
		t.Fatal("expected rollback when the replaced binary fails its probe")
	}
	if res == nil || !res.RolledBack {
		t.Fatalf("want rolled-back result, got %+v (%v)", res, err)
	}
	if res.PriorVersion != "1.0.0" {
		t.Fatalf("rollback did not prove the restored binary: %+v", res)
	}
	if got, perr := probe(oldPath, nil, 5*time.Second); perr != nil || got != "1.0.0" {
		t.Fatalf("live binary after rollback probes %q %v", got, perr)
	}
}

func TestSwapRequiresAbsolutePaths(t *testing.T) {
	if _, err := Swap("relative", "/tmp/x", "", nil, 0); err == nil {
		t.Fatal("relative binary accepted")
	}
}

func TestSwapRefusesBackupSlotCollision(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "agent")
	if e := os.WriteFile(cur, []byte("#!/bin/sh\necho 1.0.0\n"), 0o755); e != nil {
		t.Fatal(e)
	}
	cand := filepath.Join(dir, "agent.tendril-backup")
	if e := os.WriteFile(cand, []byte("#!/bin/sh\necho 1.1.0\n"), 0o755); e != nil {
		t.Fatal(e)
	}
	res, e := Swap(cur, cand, "", []string{"-version"}, 0)
	if e == nil {
		t.Fatalf("swap staged into its own backup slot instead of refusing: %+v", res)
	}
	if _, perr := os.Stat(cur); perr != nil {
		t.Fatal("the target binary moved even though the swap was refused")
	}
	if _, perr := os.Stat(cand); perr != nil {
		t.Fatal("the staged candidate in the backup slot was clobbered by a refused swap")
	}
	if _, perr := os.Stat(filepath.Join(dir, "agent.tendril-backup")); perr != nil {
		t.Fatal("backup slot should still hold the untouched candidate")
	}
	if _, e2 := Swap(cur, cur, "", []string{"-version"}, 0); e2 == nil {
		t.Fatal("swap accepted staged==binary")
	}
}
