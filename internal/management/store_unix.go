//go:build !windows

package management

import (
	"errors"
	"os"
	"syscall"
)

func localPath(string) error           { return nil }
func checkReparse(string) error        { return nil }
func protectNewDirectory(string) error { return nil } // Mkdir creates mode 0700
func createPrivateStateFile(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}
func syncStore(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func checkPrivate(f *os.File) error {
	st, e := f.Stat()
	if e != nil {
		return e
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0077 != 0 {
		return errors.New("management state must be private to the current operator")
	}
	return nil
}
