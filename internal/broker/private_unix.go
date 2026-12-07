//go:build !windows

package broker

import (
	"errors"
	"log"
	"os"

	"golang.org/x/sys/unix"
)

func privateLocalPath(string) error { return nil }

func privateCheckTarget(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return errors.New("symlinks and unexpected file types are not allowed")
	}
	return nil
}

func privateSecureDirectory(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	closeFD := func() { unix.Close(fd) }
	var stat unix.Stat_t
	if err = unix.Fstat(fd, &stat); err == nil && stat.Uid != uint32(os.Geteuid()) {
		err = errors.New("broker initialization state directory must belong to the current user")
	}
	if err == nil {
		err = unix.Fchmod(fd, 0700)
	}
	if err != nil {
		closeFD()
		return nil, err
	}
	return closeFD, nil
}

func privateVerifyRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		return err
	}
	if stat.Uid != uint32(os.Geteuid()) || stat.Mode&07777 != 0700 {
		return errors.New("broker initialization directory owner or private permissions changed during setup")
	}
	return nil
}

func privateProtectSQLiteFiles(base string) {
	for _, name := range []string{base, base + "-wal", base + "-shm"} {
		if e := os.Chmod(name, 0600); e != nil && !os.IsNotExist(e) {
			log.Printf("broker state file permission tightening failed for %s: %v", name, e)
		}
	}
}

func privateSyncRoot(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
