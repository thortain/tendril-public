//go:build !windows && !linux && !android

package presence

import (
	"context"
	"errors"
)

func ConfigureAutostart(bool) error { return errors.New("unsupported platform") }

func (a *App) RunNative(context.Context) error {
	return errors.New("desktop presence is not supported on this platform")
}
