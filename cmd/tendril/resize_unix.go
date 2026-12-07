//go:build !windows

package main

import (
	"os"
	"syscall"
)

// winchSignal reports the signal delivered when the client terminal is
// resized; Windows consoles carry no such signal (the console driver
// moves the pseudo console directly), so the watcher stays off there.
func winchSignal() os.Signal { return syscall.SIGWINCH }
