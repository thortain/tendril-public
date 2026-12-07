//go:build !windows && !linux && !android

package autoupdate

import (
	"context"
	"errors"
)

func ownedEndpoint(pid, parent int, executable string) bool { return false }

func (s installedService) validate(context.Context) (int, error) {
	return 0, errors.New("installation service management is unavailable for this launcher")
}
func (s installedService) setRunning(context.Context, bool) error {
	return errors.New("installation service management is unavailable for this launcher")
}
