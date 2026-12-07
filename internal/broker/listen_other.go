//go:build !windows

package broker

import (
	"errors"
	"syscall"
)

func addressNotAvailable(err error) bool { return errors.Is(err, syscall.EADDRNOTAVAIL) }
