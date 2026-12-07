package broker

import (
	"errors"
	"net/http"
	"time"

	"github.com/thortain/tendril-public/internal/updatecontrol"
)

// The registry mutex covers admission, stream dispatch and this lease. A
// disconnected operator cannot leave admission disabled indefinitely.
func (h *Host) controllerMaintenance(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      string `json:"attempt_id"`
		Release bool   `json:"release,omitempty"`
	}
	if decode(r, &req) != nil || !updatecontrol.ControllerID(req.ID) {
		fail(w, 400, errors.New("valid controller attempt required"))
		return
	}
	if h.updateLease != "" && time.Now().Before(h.updateLeaseUntil) && h.updateLease != req.ID {
		fail(w, 409, errors.New("UPDATE_BUSY"))
		return
	}
	if req.Release {
		h.updateLease = ""
		h.updateLeaseUntil = time.Time{}
		jsonReply(w, 200, map[string]bool{"released": true})
		return
	}
	var executing int
	err := h.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM job_history WHERE k<>? AND (json_extract(data,'$.state') IN ('starting','accepted','running') OR (json_extract(data,'$.state')='queued' AND coalesce(json_extract(data,'$.dispatch_state'),'')<>'never')))`, req.ID).Scan(&executing)
	if err != nil {
		fail(w, 500, err)
		return
	}
	tmu.Lock()
	relaying := len(tpending) != 0
	for _, gate := range tgates {
		if gate.busy {
			relaying = true
			break
		}
	}
	tmu.Unlock()
	if executing != 0 || relaying || len(h.listSessions()) != 0 {
		fail(w, 409, errors.New("UPDATE_BUSY"))
		return
	}
	h.updateLease = req.ID
	h.updateLeaseUntil = time.Now().Add(90 * time.Second)
	jsonReply(w, 200, map[string]bool{"ready": true})
}
