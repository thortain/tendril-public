package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Swap installs a verified staged binary over the running binary's path and
// recovers independently when the candidate cannot even answer its version
// probe: the prior binary is restored from the backup the swap took first.
// Recovery deliberately does not depend on the candidate process surviving;
// the probe is the only execution the candidate gets during install.
//
// The sequence is rename-first (works with a stopped service on Windows and
// is atomic on POSIX): current -> current.tendril-backup, staged -> current.
// A failed post-swap probe restores current <- backup and re-probes the
// restored binary to prove the rollback itself is healthy.

type SwapResult struct {
	AppliedVersion string `json:"applied_version"`
	BackupPath     string `json:"backup_path"`
	RolledBack     bool   `json:"rolled_back"`
	PriorVersion   string `json:"prior_version,omitempty"`
}

// probe bounds the candidate execution and output drain. Process creation is
// owned by os/exec: cancellation must not race Start's assignment of Process.
func probe(path string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = timeout
	out, err := cmd.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("candidate probe timed out after %v: %w", timeout, ctx.Err())
	}
	if err != nil {
		return "", fmt.Errorf("candidate probe failed: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func Swap(binaryPath, stagedPath, expectVersion string, probeArgs []string, timeout time.Duration) (*SwapResult, error) {
	if !filepath.IsAbs(binaryPath) || !filepath.IsAbs(stagedPath) {
		return nil, errors.New("swap requires absolute -binary and -staged paths")
	}
	if len(probeArgs) == 0 {
		probeArgs = []string{"-version"}
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if _, err := os.Stat(binaryPath); err != nil {
		return nil, fmt.Errorf("current binary unreadable: %w", err)
	}
	// The candidate must at least execute and report before anything moves.
	candVersion, err := probe(stagedPath, probeArgs, timeout)
	if err != nil {
		return nil, fmt.Errorf("refusing to install: %w", err)
	}
	if expectVersion != "" && candVersion != expectVersion {
		return nil, fmt.Errorf("refusing to install: candidate reports %q, expected %q", candVersion, expectVersion)
	}
	dir := filepath.Dir(binaryPath)
	backup := filepath.Join(dir, filepath.Base(binaryPath)+".tendril-backup")
	// A recovery swap that points -staged at the very slot this swap will
	// use for its backup would clobber the candidate mid-move (the first
	// rename overwrites it) and leave the target missing. Refuse before ANY
	// rename; recovering a retained backup means copying it to a new name.
	if filepath.Clean(stagedPath) == filepath.Clean(backup) {
		return nil, fmt.Errorf("staged candidate occupies the backup slot %s: copy the retained backup to a new name and swap that", backup)
	}
	if filepath.Clean(stagedPath) == filepath.Clean(binaryPath) {
		return nil, fmt.Errorf("staged candidate and target binary are the same file")
	}

	priorVersion := ""
	if pv, perr := probe(binaryPath, probeArgs, timeout); perr == nil {
		priorVersion = pv
	}

	if err := os.Rename(binaryPath, backup); err != nil {
		return nil, fmt.Errorf("could not set aside the current binary (is the service still running on Windows? stop it first): %w", err)
	}
	install := func() error {
		renameErr := os.Rename(stagedPath, binaryPath)
		if renameErr == nil {
			return nil
		}
		// Staged file lives on another volume: copy next to the target,
		// then rename within the directory.
		tmp := filepath.Join(dir, filepath.Base(binaryPath)+".staging")
		src, e := os.Open(stagedPath)
		if e != nil {
			return e
		}
		defer src.Close()
		dst, e := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if e != nil {
			return e
		}
		if _, e = io.Copy(dst, src); e != nil {
			dst.Close()
			os.Remove(tmp)
			return e
		}
		if e = dst.Close(); e != nil {
			os.Remove(tmp)
			return e
		}
		_ = renameErr // the copy path is the documented cross-volume fallback
		return os.Rename(tmp, binaryPath)
	}
	if err := install(); err != nil {
		// Undo the set-aside; nothing else moved.
		if rerr := os.Rename(backup, binaryPath); rerr != nil {
			return nil, fmt.Errorf("install failed (%v) AND rollback failed (%v): binary is at %s, restore it manually", err, rerr, backup)
		}
		return nil, fmt.Errorf("install failed before replacement: %w", err)
	}
	if err := os.Chmod(binaryPath, 0o755); err != nil {
		return nil, fmt.Errorf("replaced binary is not executable and rollback would itself be suspect: %w", err)
	}
	// Post-swap proof: the replaced path must answer exactly like the staged
	// candidate did. If it does not, the swap rolls itself back.
	applied, err := probe(binaryPath, probeArgs, timeout)
	if err != nil || (expectVersion != "" && applied != expectVersion) {
		if rerr := os.Rename(backup, binaryPath); rerr != nil {
			return nil, fmt.Errorf("post-swap probe failed (%v) AND restore failed (%v): binary is at %s, restore it manually", err, rerr, backup)
		}
		restored, rerr := probe(binaryPath, probeArgs, timeout)
		result := &SwapResult{RolledBack: true, BackupPath: backup, PriorVersion: restored}
		if rerr != nil {
			return result, fmt.Errorf("rolled back but the restored binary also fails its probe: %v", rerr)
		}
		if expectVersion != "" {
			return result, fmt.Errorf("post-swap candidate probe reported %q (expected %q); rolled back to prior version %s", applied, expectVersion, restored)
		}
		return result, fmt.Errorf("post-swap candidate probe failed where staged probe succeeded; rolled back to prior version %s", restored)
	}
	return &SwapResult{AppliedVersion: applied, BackupPath: backup, PriorVersion: priorVersion}, nil
}
