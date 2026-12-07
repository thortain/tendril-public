//go:build !windows

package broker

import (
	"os"
	"path/filepath"
	"syscall"
)

// lockStateDir holds an exclusive OS lock for the lifetime of the process,
// so two brokers (for example a restored copy started by mistake) cannot
// command endpoints from one state directory at the same time.
func lockStateDir(dir string) (*os.File, error) {
	f, e := os.OpenFile(filepath.Join(dir, "host.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}
