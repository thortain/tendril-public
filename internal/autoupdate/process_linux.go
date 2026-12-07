//go:build linux || android

package autoupdate

import (
	"os/exec"
	"syscall"
)

// Keep the endpoint attached to its supervisor even outside systemd (Termux).
// Go applies Pdeathsig in the child before exec.
func quiet(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} }
