//go:build android

package endpoint

import (
	"context"
	"github.com/thortain/tendril-public/internal/protocol"
	"os"
	"os/exec"
	"time"
)

const termuxNotification = "/data/data/com.termux/files/usr/bin/termux-notification"

func (r *runner) notificationStatus() *protocol.NotificationStatus {
	if r.config.Route != "termux" || r.notificationSession == "" {
		return nil
	}
	fi, err := os.Stat(termuxNotification)
	if err != nil || fi.IsDir() || fi.Mode()&0111 == 0 {
		return &protocol.NotificationStatus{Reason: "provider_unavailable", Updated: time.Now().UTC()}
	}
	return &protocol.NotificationStatus{Available: true, SessionID: r.notificationSession, Updated: time.Now().UTC()}
}
func (r *runner) sendNotification(ctx context.Context, j protocol.Job) (protocol.Result, string) {
	if j.Expires.IsZero() || !time.Now().Before(j.Expires) {
		return protocol.Result{Error: "DEADLINE_EXPIRED: notification did not start"}, "expired"
	}
	cmd := exec.CommandContext(ctx, termuxNotification, "--id", "tendril-job-"+j.ID, "--title", j.Request.NotificationTitle, "--content", j.Request.NotificationMessage)
	if !time.Now().Before(j.Expires) {
		return protocol.Result{Error: "DEADLINE_EXPIRED: notification did not start"}, "expired"
	}
	if err := cmd.Start(); err != nil {
		return protocol.Result{Error: "NOTIFICATION_PROVIDER_UNAVAILABLE"}, "failed"
	}
	if err := cmd.Wait(); err != nil {
		return protocol.Result{Error: "NOTIFICATION_OUTCOME_UNKNOWN"}, "outcome_unknown"
	}
	return protocol.Result{Encoding: "raw-bytes", Stdout: []byte("Notification provider accepted request; display and reading are not confirmed.")}, "succeeded"
}
