//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

func shutdownSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }

func runService(string, string) error {
	return fmt.Errorf("-service is Windows-only; use systemd or Termux supervision on this platform")
}
