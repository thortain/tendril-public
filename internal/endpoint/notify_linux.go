//go:build linux && !android

package endpoint

import (
	"context"
	"errors"
	"github.com/thortain/tendril-public/internal/notify"
	"github.com/thortain/tendril-public/internal/protocol"
	"time"
)

func (r *runner) notificationStatus() *protocol.NotificationStatus {
	if r.config.Route == "adb" {
		return &protocol.NotificationStatus{Reason: "unsupported", Updated: time.Now().UTC()}
	}
	session, err := notify.Discover()
	if err != nil {
		reason := "companion_unavailable"
		if errors.Is(err, notify.ErrNoSession) {
			reason = "no_session"
		} else if errors.Is(err, notify.ErrProviderUnavailable) {
			reason = "provider_unavailable"
		}
		return &protocol.NotificationStatus{Reason: reason, Updated: time.Now().UTC()}
	}
	return &protocol.NotificationStatus{Available: true, SessionID: session, Updated: time.Now().UTC()}
}
func (r *runner) sendNotification(ctx context.Context, j protocol.Job) (protocol.Result, string) {
	s, e := notify.Send(j.Request.NotificationSession, j.ID, j.Request.NotificationTitle, j.Request.NotificationMessage, j.Expires)
	if e != nil {
		return protocol.Result{Error: "NOTIFICATION_OUTCOME_UNKNOWN"}, "outcome_unknown"
	}
	switch s {
	case "accepted":
		return protocol.Result{Encoding: "raw-bytes", Stdout: []byte("Notification provider accepted request; display and reading are not confirmed.")}, "succeeded"
	case "expired":
		return protocol.Result{Error: "DEADLINE_EXPIRED: notification did not start"}, "expired"
	case "session_changed", "refused":
		return protocol.Result{Error: "NOTIFICATION_UNAVAILABLE_OR_SESSION_CHANGED"}, "failed"
	default:
		return protocol.Result{Error: "NOTIFICATION_OUTCOME_UNKNOWN"}, "outcome_unknown"
	}
}
