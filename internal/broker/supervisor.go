package broker

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"net/http"
	"slices"
	"time"
)

// Supervisors share enrollment, never the endpoint execution stream. They may
// receive only signed-feed update requests, and cannot return arbitrary jobs.
type supervisorConnection struct {
	installation bool
	epoch        string
	device       protocol.Device
	status       protocol.UpdaterStatus
	seen         time.Time
	out          chan protocol.Job
	stop         chan struct{}
}

// A capability change names the existing enrolled key so a stale operator
// selection cannot change the grants of a replacement device.
func (h *Host) configureInstallation(w http.ResponseWriter, r *http.Request) {
	var q struct {
		DeviceID string `json:"device_id"`
		Route    string `json:"route"`
		Profile  string `json:"profile"`
		Key      string `json:"expected_public_key_sha256"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decode(r, &q); err != nil || q.Enabled == nil || len(q.Key) != 64 {
		fail(w, 400, errors.New("exact enrolled identity and update mode required"))
		return
	}
	d, err := h.loadDevice(q.DeviceID, q.Route)
	if err != nil || d.Revoked || d.Route == "adb" || d.Profile != q.Profile || d.PublicKeySHA256 != q.Key || !protocol.CapabilityAllowed(d.Capabilities, "exec") {
		fail(w, 403, errors.New("enrollment does not authorize installation management"))
		return
	}
	const cap = "installation.update"
	if slices.Contains(d.Capabilities, cap) != *q.Enabled {
		// Include old endpoint-mediated attempts and uncertain outcomes.
		var count int
		err = h.db.QueryRow(`SELECT count(*) FROM job_history WHERE json_extract(data,'$.request.device_id')=? AND json_extract(data,'$.request.route')=? AND json_extract(data,'$.request.operation')='agent.update' AND json_extract(data,'$.state') NOT IN ('succeeded','failed','cancelled','expired','timed_out')`, d.ID, d.Route).Scan(&count)
		if err != nil || count != 0 {
			fail(w, 409, errors.New("update outcome must be reconciled before changing management"))
			return
		}
		if *q.Enabled {
			d.Capabilities = append(d.Capabilities, cap)
		} else {
			d.Capabilities = slices.DeleteFunc(d.Capabilities, func(c string) bool { return c == cap })
		}
		if err = h.saveDevice(d); err != nil {
			fail(w, 500, err)
			return
		}
		if c := h.conns[deviceKey(d.ID, d.Route)]; c != nil {
			c.device.Capabilities = slices.Clone(d.Capabilities)
		}
	}
	jsonReply(w, 200, map[string]bool{"installation_managed": *q.Enabled})
}

func (h *Host) liveSupervisor(key string) *supervisorConnection {
	s := h.updaters[key]
	if s == nil || time.Since(s.seen) < 0 || time.Since(s.seen) > 20*time.Second {
		return nil
	}
	return s
}
func (h *Host) observedUpdater(d protocol.Device) *protocol.UpdaterStatus {
	installation := protocol.CapabilityAllowed(d.Capabilities, "installation.update")
	if s := h.liveSupervisor(deviceKey(d.ID, d.Route)); s != nil && s.installation == installation {
		u := s.status
		u.Independent = true
		u.Installation = installation
		u.Updated = s.seen
		return &u
	}
	if installation {
		return nil
	}
	u := protocol.SafeUpdaterStatus(d.Updater)
	if u != nil {
		u.Independent = false
		u.Installation = false
		u.RecoveryReady = false
	}
	return u
}

// Unknown supervisor outcomes keep the execution fence. Reconnection may
// reconcile the original attempt but never sends it again.
func (h *Host) supervisorPending(key string) bool {
	jobs, e := h.allJobs()
	if e != nil {
		return true
	}
	for _, j := range jobs {
		if j.Supervisor && deviceKey(j.Request.DeviceID, j.Request.Route) == key && (!protocol.Terminal(j.State) || j.State == "outcome_unknown") {
			return true
		}
	}
	return false
}
func (h *Host) submitSupervisorUpdate(w http.ResponseWriter, req protocol.Request, d protocol.Device) {
	key := deviceKey(d.ID, d.Route)
	s := h.liveSupervisor(key)
	if s == nil || s.installation != protocol.CapabilityAllowed(d.Capabilities, "installation.update") || !s.status.Available || s.status.State != "ready" || d.Route == "adb" {
		fail(w, 409, errors.New("UPDATER_UNAVAILABLE"))
		return
	}
	if h.supervisorPending(key) {
		fail(w, 409, errors.New("UPDATE_REQUEST_PENDING"))
		return
	}
	online := h.conns[key].online(time.Now())
	if req.Recover && (online || !s.status.RecoveryReady) {
		fail(w, 409, errors.New("RECOVERY_NOT_READY"))
		return
	}
	if !online && !req.Recover {
		fail(w, 409, errors.New("RECOVERY_CONFIRMATION_REQUIRED"))
		return
	}
	now := time.Now().UTC()
	j := protocol.Job{Supervisor: true, InstallationUpdate: s.installation, ID: ID(), Request: req, Digest: protocol.Digest(req), State: "queued", DispatchState: "issued", Created: now, Updated: now, Expires: now.Add(30 * time.Second), Identity: d.Identity}
	if err := h.admitJob(j); err != nil {
		fail(w, 409, err)
		return
	}
	if c := h.conns[key]; c != nil {
		c.maintenance = true
	}
	select {
	case s.out <- j:
	default:
		j.State = "outcome_unknown"
		j.Result.Error = "UPDATE_DELIVERY_UNKNOWN"
		_ = h.saveJob(j)
	}
	jsonReply(w, 202, j)
}
func (h *Host) supervisorStatus(s *supervisorConnection, u *protocol.UpdaterStatus) error {
	safe := protocol.SafeUpdaterStatus(u)
	if safe == nil {
		return errors.New("invalid supervisor status")
	}
	s.status = *safe
	s.status.Independent = true
	s.seen = time.Now().UTC()
	if safe.AttemptID == "" {
		return nil
	}
	j, e := h.loadJob(safe.AttemptID)
	if e != nil {
		return nil
	} // Historical local attempt may predate broker retention.
	if j.Request.DeviceID != s.device.ID || j.Request.Route != s.device.Route || j.Request.Profile != s.device.Profile {
		return errors.New("attempt target mismatch")
	}
	// An upgraded supervisor can retain a legacy, endpoint-mediated attempt.
	// Its status is informative, but this channel must not settle that job.
	if !j.Supervisor || j.InstallationUpdate != s.installation {
		return nil
	}
	if protocol.Terminal(j.State) && j.State != "outcome_unknown" {
		return nil
	}
	j.Updated = s.seen
	if safe.State == "checking" {
		j.State = "running"
		if j.StartedAt.IsZero() {
			j.StartedAt = s.seen
		}
	}
	if safe.State == "ready" && safe.Result != "" {
		j.State = "failed"
		switch safe.Result {
		case "updated", "up_to_date":
			j.State = "succeeded"
		case "unknown":
			j.State = "outcome_unknown"
		}
		j.FinishedAt = s.seen
		j.RecoveryPending = j.State == "outcome_unknown"
		j.Result.Encoding = "utf-8"
		j.Result.Stdout = []byte(safe.Result)
		j.Result.Error = safe.ErrorCode
	}
	if e = h.saveJob(j); e != nil {
		return e
	}
	if c := h.conns[deviceKey(s.device.ID, s.device.Route)]; c != nil {
		c.maintenance = h.supervisorPending(deviceKey(s.device.ID, s.device.Route))
	}
	return nil
}
func (h *Host) connectSupervisor(stream grpc.ServerStream, cert *x509.Certificate, hello protocol.Message) error {
	if hello.Version != protocol.Version || hello.Device == nil || hello.Device.Updater == nil {
		return errors.New("invalid supervisor hello")
	}
	h.mu.Lock()
	d, e := h.loadDevice(cert.Subject.CommonName, cert.Subject.OrganizationalUnit[0])
	installation := hello.Kind == "installation-hello"
	authorized := func(current protocol.Device) bool {
		return deviceCredentialMatches(current, cert) && protocol.CapabilityAllowed(current.Capabilities, "agent.update") &&
			protocol.CapabilityAllowed(current.Capabilities, "installation.update") == installation && current.Profile == hello.Device.Profile
	}
	if e != nil || !authorized(d) || d.Route == "adb" || hello.Device.ID != d.ID || hello.Device.Route != d.Route {
		h.mu.Unlock()
		return errors.New("supervisor denied")
	}
	key := deviceKey(d.ID, d.Route)
	s := &supervisorConnection{installation: installation, epoch: ID(), device: d, out: make(chan protocol.Job, 1), stop: make(chan struct{})}
	if h.updaters == nil {
		h.updaters = map[string]*supervisorConnection{}
	}
	if old := h.updaters[key]; old != nil {
		close(old.stop)
	}
	h.updaters[key] = s
	e = h.supervisorStatus(s, hello.Device.Updater)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.updaters[key] == s {
			delete(h.updaters, key)
			jobs, err := h.allJobs()
			if err == nil {
				for _, j := range jobs {
					if j.Supervisor && j.InstallationUpdate == s.installation && deviceKey(j.Request.DeviceID, j.Request.Route) == key && !protocol.Terminal(j.State) {
						j.State = "outcome_unknown"
						j.RecoveryPending = true
						j.Result.Error = "UPDATE_CONNECTION_LOST"
						j.Updated = time.Now().UTC()
						_ = h.saveJob(j)
					}
				}
			}
		}
	}()
	if e != nil {
		return e
	}
	if e = protocol.Send(stream, protocol.Message{Kind: "supervisor-welcome", Epoch: s.epoch, BrokerID: h.cfg.BrokerID}); e != nil {
		return e
	}
	input := make(chan protocol.Message)
	errs := make(chan error, 1)
	go func() {
		for {
			m, err := protocol.Recv(stream)
			if err != nil {
				errs <- err
				return
			}
			select {
			case input <- m:
			case <-stream.Context().Done():
				return
			case <-s.stop:
				return
			}
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stream.Context().Done():
			return stream.Context().Err()
		case <-s.stop:
			return errors.New("supervisor replaced")
		case e := <-errs:
			return e
		case <-tick.C:
			h.mu.Lock()
			current, err := h.loadDevice(d.ID, d.Route)
			ok := err == nil && authorized(current) && h.liveSupervisor(key) == s
			jobs, jobErr := h.allJobs()
			if jobErr == nil {
				for _, j := range jobs {
					if j.Supervisor && j.InstallationUpdate == s.installation && deviceKey(j.Request.DeviceID, j.Request.Route) == key && j.State == "queued" && time.Now().After(j.Expires) {
						j.State = "outcome_unknown"
						j.RecoveryPending = true
						j.Result.Error = "UPDATE_ACKNOWLEDGEMENT_UNKNOWN"
						j.Updated = time.Now().UTC()
						_ = h.saveJob(j)
					}
				}
			}
			h.mu.Unlock()
			if !ok {
				return errors.New("supervisor stale or revoked")
			}
		case m := <-input:
			h.mu.Lock()
			current, err := h.loadDevice(d.ID, d.Route)
			if err == nil && (!authorized(current) || h.updaters[key] != s) {
				err = errors.New("supervisor revoked")
			}
			if err == nil && (m.Version != protocol.Version || m.Epoch != s.epoch || m.Kind != "supervisor-status" || m.Device == nil) {
				err = errors.New("invalid supervisor frame")
			}
			if err == nil {
				err = h.supervisorStatus(s, m.Device.Updater)
			}
			h.mu.Unlock()
			if err != nil {
				return err
			}
		case j := <-s.out:
			h.mu.Lock()
			current, err := h.loadDevice(d.ID, d.Route)
			ok := err == nil && authorized(current) && current.Profile == j.Request.Profile && j.InstallationUpdate == s.installation && time.Now().Before(j.Expires) && h.updaters[key] == s
			h.mu.Unlock()
			if !ok {
				return errors.New("update authorization changed")
			}
			if e = protocol.Send(stream, protocol.Message{Kind: "supervisor-update", Epoch: s.epoch, Job: &j}); e != nil {
				return e
			}
		}
	}
}

// Kept separate from endpoint record admission: an executor cannot forge an
// independent supervisor's receipt even though both own the same enrollment.
func (h *Host) supervisorJob(id string) bool {
	var b []byte
	if h.db.QueryRow("SELECT data FROM job_history WHERE k=?", id).Scan(&b) != nil {
		return false
	}
	var j protocol.Job
	return json.Unmarshal(b, &j) == nil && j.Supervisor
}
