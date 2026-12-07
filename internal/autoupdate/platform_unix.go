//go:build !windows

package autoupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func samePath(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }
func replace(a, b string) error {
	if err := os.Rename(a, b); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(b))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func lock(path string) (func(), error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, e
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}
func contain(cmd *exec.Cmd) (func(), error) { return func() {}, nil }
