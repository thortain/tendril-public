package broker

import (
	"context"
	"fmt"
	"net"
	"time"
)

// At boot the configured private interface can appear after SCM starts us.
// Retry only address-not-available, against the same address, within the SCM
// readiness deadline. Invalid configuration, permission and occupied-port
// failures remain immediate. There is never a wildcard/public fallback.
func listenDevice(ctx context.Context, address string) (net.Listener, error) {
	deadline := time.Now().Add(20 * time.Second)
	for {
		listener, err := net.Listen("tcp4", address)
		if err == nil {
			return listener, nil
		}
		if !addressNotAvailable(err) || time.Now().After(deadline) {
			return nil, fmt.Errorf("device listener bind: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
