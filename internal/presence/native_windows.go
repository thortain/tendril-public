//go:build windows

package presence

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func desktopAvailable() error {
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		return err
	}
	if session == 0 {
		return errors.New("tray requires a signed-in desktop session")
	}
	return nil
}
func openBrowser(value string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	dest, _ := windows.UTF16PtrFromString(value)
	return windows.ShellExecute(0, verb, dest, nil, nil, windows.SW_SHOWNORMAL)
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func startupCommand() string {
	exe, _ := os.Executable()
	args := append([]string{exe}, startupArgs()...)
	for i, s := range args {
		args[i] = syscall.EscapeArg(s)
	}
	return strings.Join(args, " ")
}
func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, _ := k.GetStringValue("Tendril")
	return v == startupCommand()
}
func setAutostart(enabled bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	previous, _, err := k.GetStringValue("Tendril")
	if err == nil && previous != startupCommand() {
		return errors.New("another Tendril startup entry exists")
	}
	if enabled {
		return k.SetStringValue("Tendril", startupCommand())
	}
	if err == registry.ErrNotExist {
		return nil
	}
	return k.DeleteValue("Tendril")
}
func Lock(state string) (func(), error) {
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(filepath.Join(state, "tray.lock"))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}
