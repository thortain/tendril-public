//go:build windows

package dashboard

import "golang.org/x/sys/windows"

// OpenURL asks the shell to open the browser without a console helper.
func OpenURL(value string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, dest, nil, nil, windows.SW_SHOWNORMAL)
}
