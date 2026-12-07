package dashboard

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func deviceUpdateAction(d protocol.Device) deviceAction {
	a := deviceAction{ID: "agent-update", Label: "Update"}
	u := protocol.SafeUpdaterStatus(d.Updater)
	switch {
	case d.Revoked:
		a.Reason = "This route is revoked."
	case !d.Online && (u == nil || !u.Independent || !u.RecoveryReady):
		a.Reason = "This route is offline. Update requests are never queued offline."
	case d.Route == "adb":
		a.Reason = "The ADB bridge is maintained on its controller. Select the device's Termux route to update its agent."
	case !slices.Contains(d.Capabilities, "exec"):
		a.Reason = "This route does not grant agent maintenance."
	case u == nil:
		a.Reason = "Updater status is not reported. Install a compatible signed-update supervisor first."
	case time.Since(u.Updated) < 0 || time.Since(u.Updated) > 20*time.Second:
		a.Reason = "Updater status is stale. Refresh details after it reconnects."
	case u.State == "checking":
		a.Reason = "An update check is already in progress."
	case !u.Available:
		a.Reason = "The update supervisor is unavailable."
	default:
		a.Enabled = true
		if !d.Online {
			a.Label = "Recover and update"
		}
	}
	return a
}

func (s *Server) deviceUpdateAPI(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		failure(w, 405, "method not allowed")
		return
	}
	// Deliberately excludes paths, feeds, signing keys and executable arguments.
	var in struct {
		deviceTarget
		RequestID string `json:"request_id"`
		Recover   bool   `json:"recover,omitempty"`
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
		failure(w, 409, "The device identity changed. Reopen its details before updating.")
		return
	}
	if !jobID.MatchString(in.RequestID) {
		failure(w, 400, "A stable request ID is required.")
		return
	}
	if action := deviceUpdateAction(d); !action.Enabled {
		failure(w, 409, action.Reason)
		return
	}
	req := protocol.Request{Version: protocol.Version, RequestID: in.RequestID, DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "agent.update", TimeoutMS: 30000}
	if in.Recover != !d.Online {
		failure(w, 409, "The connection changed. Review the current update action.")
		return
	}
	req.Recover = in.Recover
	var job protocol.Job
	if err := s.broker.Call(ctx, "POST", "/v1/jobs", req, &job); err != nil {
		upstreamFailure(w, err, in.RequestID)
		return
	}
	reply(w, 202, job)
}
