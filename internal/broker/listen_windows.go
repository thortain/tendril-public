package broker

import (
	"errors"
	"golang.org/x/sys/windows"
)

func addressNotAvailable(err error) bool { return errors.Is(err, windows.WSAEADDRNOTAVAIL) }
