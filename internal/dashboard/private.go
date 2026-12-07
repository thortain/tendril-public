package dashboard

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// writeLauncherKey publishes a key only after its dedicated directory is private.
// The caller must already own the listening socket for this port.
func writeLauncherKey(stateDir, port, key string) error {
	if !filepath.IsAbs(stateDir) || filepath.Clean(stateDir) == filepath.Dir(filepath.Clean(stateDir)) {
		return errors.New("dashboard state directory must be an absolute dedicated directory")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port || key == "" {
		return errors.New("invalid dashboard launcher key parameters")
	}
	stateDir = filepath.Clean(stateDir)
	if err := privateLocalPath(stateDir); err != nil {
		return err
	}
	// Reject links in existing ancestors as well as the final directory. Do this
	// before MkdirAll so an existing junction cannot redirect directory creation.
	for path := stateDir; ; path = filepath.Dir(path) {
		if err := privateCheckTarget(path, true); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("dashboard state path is unsafe: %w", err)
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		return err
	}
	name := "launcher-" + port + ".key"
	if err := privateCheckTarget(filepath.Join(stateDir, name), false); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("dashboard launcher key target is unsafe: %w", err)
	}
	before, err := os.Lstat(stateDir)
	if err != nil {
		return err
	}
	release, err := privateSecureDirectory(stateDir)
	if err != nil {
		return fmt.Errorf("secure dashboard state directory: %w", err)
	}
	defer release()
	root, err := os.OpenRoot(stateDir)
	if err != nil {
		return err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(before, opened) {
		return errors.New("dashboard state directory changed during setup")
	}
	if err := privateVerifyRoot(root); err != nil {
		return err
	}
	if err := privateCheckTarget(filepath.Join(stateDir, name), false); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("dashboard launcher key target is unsafe: %w", err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	temp := ".launcher-" + hex.EncodeToString(random[:]) + ".tmp"
	f, err := root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	defer f.Close()
	if err := privateSecureFile(f, filepath.Join(stateDir, temp)); err != nil {
		return fmt.Errorf("secure dashboard launcher key: %w", err)
	}
	if _, err := f.WriteString(key); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := privateCheckTarget(filepath.Join(stateDir, name), false); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("dashboard launcher key target is unsafe: %w", err)
	}
	if err := root.Rename(temp, name); err != nil {
		return err
	}
	return privateSyncDirectory(stateDir)
}
