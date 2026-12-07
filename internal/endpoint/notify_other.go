//go:build !android && !linux && !windows

package endpoint

import (
	"context"
	"github.com/thortain/tendril-public/internal/protocol"
	"time"
)

func (r *runner) notificationStatus() *protocol.NotificationStatus {
	return &protocol.NotificationStatus{Reason: "companion_unavailable", Updated: time.Now().UTC()}
}
func (r *runner) sendNotification(context.Context, protocol.Job) (protocol.Result, string) {
	return protocol.Result{Error: "NOTIFICATION_PROVIDER_UNAVAILABLE"}, "failed"
}
