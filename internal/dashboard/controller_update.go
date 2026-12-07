package dashboard

import (
	"net/http"
	"os"
	"time"

	"github.com/thortain/tendril-public/internal/updatecontrol"
)

// This runs behind the same operator session, origin and CSRF checks as device
// updates. The local service remains reachable while the broker restarts.
func (s *Server) controllerUpdateAPI(w http.ResponseWriter, r *http.Request) {
	dir := s.controllerInbox
	if dir == "" {
		dir = updatecontrol.ControllerInbox()
	}
	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("request_id")
		if id != "" && !updatecontrol.ControllerID(id) {
			failure(w, 400, "Invalid update request ID.")
			return
		}
		if dir == "" {
			reply(w, 200, map[string]bool{"configured": false})
			return
		}
		status, err := updatecontrol.ControllerStatus(dir, id)
		if os.IsNotExist(err) {
			reply(w, 200, map[string]bool{"configured": id != "", "pending": id != ""})
			return
		}
		if err != nil {
			failure(w, 503, "Broker update status is unavailable.")
			return
		}
		age := s.now().Sub(status.Updated)
		reply(w, 200, map[string]any{"configured": true, "ready": status.Available && status.State == "ready" && age >= 0 && age <= 20*time.Second, "status": status})
	case http.MethodPost:
		var req struct {
			ID string `json:"request_id"`
		}
		if err := readJSON(w, r, &req); err != nil || !updatecontrol.ControllerID(req.ID) {
			failure(w, 400, "An update request ID is required.")
			return
		}
		if err := updatecontrol.RequestControllerUpdate(dir, req.ID, s.now()); err != nil {
			failure(w, 409, "Broker update could not be queued. Check the installation manager.")
			return
		}
		reply(w, 202, map[string]string{"request_id": req.ID})
	default:
		w.Header().Set("Allow", "GET, POST")
		failure(w, 405, "Method unavailable.")
	}
}
