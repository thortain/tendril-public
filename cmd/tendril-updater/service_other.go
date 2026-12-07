//go:build !windows

package main

import (
	"errors"
	"github.com/thortain/tendril-public/internal/autoupdate"
)

func runService(autoupdate.Config) error {
	return errors.New("use systemd or the Termux launcher on this platform")
}
