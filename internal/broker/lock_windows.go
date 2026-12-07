//go:build windows

package broker

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// lockStateDir holds an exclusive OS handle for the lifetime of the process,
// so two brokers (for example a restored copy started by mistake) cannot
// command endpoints from one state directory at the same time.
func lockStateDir(dir string) (*os.File, error) {
	path := filepath.Join(dir, "host.lock")
	h, e := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, e
	}
	return os.NewFile(uintptr(h), path), nil
}
