//go:build !linux || android

package autoupdate

import "errors"

func freezeRecovery(ch *child) (func(), error) {
	return func() {}, errors.New("UPDATE_RECOVERY_BLOCKED: platform needs normal drain")
}
