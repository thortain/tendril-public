package dashboard

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func deviceNotificationAction(d protocol.Device) deviceAction {
	a := deviceAction{ID: "notification", Label: "Send notification"}
	n := protocol.SafeNotificationStatus(d.Notification)
	switch {
	case d.Revoked:
		a.Reason = "This route is revoked."
	case !d.Online:
		a.Reason = "This route is offline. Notifications are never queued offline."
	case d.Route == "adb":
		a.Reason = "Use the device's Termux route for Android notifications."
	case !slices.Contains(d.Capabilities, "exec"):
		a.Reason = "This route does not grant notification delivery."
	case n == nil:
		a.Reason = "Notification support is not reported. Update the agent and desktop companion first."
	case time.Since(n.Updated) < 0 || time.Since(n.Updated) > 20*time.Second:
		a.Reason = "Notification availability is stale. Refresh the device details."
	case !n.Available:
		a.Reason = map[string]string{
			"unsupported":           "Notifications are unavailable on this route.",
			"no_session":            "No signed-in graphical desktop is available on this device.",
			"companion_unavailable": "Start the Tendril tray in the intended desktop session to receive notifications.",
			"provider_unavailable":  "The device's notification service is unavailable. On Android, check Termux:API and notification permissions.",
			"permission_denied":     "The device does not permit notification delivery to this session.",
		}[n.Reason]
		if a.Reason == "" {
			a.Reason = "The device's notification service is unavailable."
		}
	default:
		a.Enabled = true
	}
	return a
}

func (s *Server) deviceNotificationAPI(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		failure(w, 405, "method not allowed")
		return
	}
	var in struct {
		deviceTarget
		RequestID string `json:"request_id"`
		Session   string `json:"notification_session"`
		Title     string `json:"notification_title"`
		Message   string `json:"notification_message"`
	}
	if err := readJSON(w, r, &in); err != nil {
		failure(w, 400, err.Error())
		return
	}
	d, err := s.findDevice(ctx, in.deviceTarget)
	if err != nil {
		upstreamFailure(w, err, "")
		return
	}
	if in.Identity != deviceIdentity(d) {
		failure(w, 409, "The device identity changed. Reopen its details before sending a notification.")
		return
	}
	if action := deviceNotificationAction(d); !action.Enabled {
		failure(w, 409, action.Reason)
		return
	}
	if in.Session != d.Notification.SessionID {
		failure(w, 409, "The notification session changed. Close and reopen the notification form before sending.")
		return
	}
	if !jobID.MatchString(in.RequestID) {
		failure(w, 400, "A stable request ID is required.")
		return
	}
	req := protocol.Request{Version: protocol.Version, RequestID: in.RequestID, DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "notification.send", TimeoutMS: 30000, NotificationSession: in.Session, NotificationTitle: in.Title, NotificationMessage: in.Message}
	if err := req.Validate(); err != nil {
		failure(w, 400, err.Error())
		return
	}
	var job protocol.Job
	if err := s.broker.Call(ctx, "POST", "/v1/jobs", req, &job); err != nil {
		upstreamFailure(w, err, in.RequestID)
		return
	}
	reply(w, 202, job)
}
