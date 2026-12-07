//go:build !windows && !darwin && !linux

package endpoint

import (
	"errors"
)

func newPtyBackend(cols, rows int32) (ptyBackend, error) {
	return nil, errors.New("terminal sessions are not yet supported on this platform")
}

func defaultShell() string { return "/bin/sh" }
