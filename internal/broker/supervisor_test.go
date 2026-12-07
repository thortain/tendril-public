package broker

import (
	"context"
	"encoding/json"
	"github.com/thortain/tendril-public/internal/protocol"
	"testing"
	"time"
)

func TestSupervisorRecoveryAdmissionAndReconciliation(t *testing.T) {
	h, c, j := recoveryFixture(t)
	key := deviceKey(c.device.ID, c.device.Route)
	s := &supervisorConnection{device: c.device, seen: time.Now(), status: protocol.UpdaterStatus{Available: true, State: "ready", RecoveryReady: true}, out: make(chan protocol.Job, 1)}
	h.updaters = map[string]*supervisorConnection{key: s}
	h.conns[key] = c
	req := j.Request
	req.Operation = "agent.update"
	req.Executable = ""
	req.QueueIfOffline = false
	req.TimeoutMS = 30000
	if w := apiRequest(t, h, "/v1/jobs", req, true); w.Code != 409 {
		t.Fatal("offline update did not require recovery", w.Body.String())
	}
	req.Recover = true
	w := apiRequest(t, h, "/v1/jobs", req, true)
	if w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	var update protocol.Job
	if err := json.Unmarshal(w.Body.Bytes(), &update); err != nil {
		t.Fatal(err)
	}
	delivered := <-s.out
	if !delivered.Supervisor || delivered.ID != update.ID || !c.maintenance {
		t.Fatal("missing independent delivery/fence")
	}
	if w := apiRequest(t, h, "/v1/jobs", req, true); w.Code != 200 {
		t.Fatal("retry did not recover original job")
	}
	if len(s.out) != 0 {
		t.Fatal("duplicate update delivered")
	}
	if w := apiRequest(t, h, "/v1/jobs", j.Request, true); w.Code != 409 {
		t.Fatal("queued work admitted during recovery", w.Body.String())
	}
	if err := h.dispatch(c); err != nil || len(c.out) != 0 {
		t.Fatal("supervisor job dispatched to executor", err)
	}
	forged := update
	forged.Supervisor = false
	forged.State = "succeeded"
	forged.Seq = 1
	if err := h.record(c, forged); err == nil {
		t.Fatal("executor forged supervisor completion")
	}
	update.State = "outcome_unknown"
	update.RecoveryPending = true
	if err := h.saveJob(update); err != nil {
		t.Fatal(err)
	}
	if !h.supervisorPending(key) {
		t.Fatal("unknown outcome released fence")
	}
	status := protocol.UpdaterStatus{Available: true, State: "ready", AttemptID: update.ID, Result: "updated"}
	if err := h.supervisorStatus(s, &status); err != nil {
		t.Fatal(err)
	}
	got, err := h.loadJob(update.ID)
	if err != nil || got.State != "succeeded" || got.RecoveryPending || c.maintenance {
		t.Fatal("authenticated late receipt failed", got, err)
	}
	if len(c.out) != 0 {
		t.Fatal("reconciliation automatically replayed work")
	}
	s.seen = time.Now().Add(-time.Minute)
	if h.observedUpdater(c.device) != nil {
		t.Fatal("stale connection advertised")
	}
}

func TestSupervisorUpdateAdmissionSurvivesProtectedJobCapacity(t *testing.T) {
	h, c, job := recoveryFixture(t)
	seedJobs(t, h, jobRecordLimit, "outcome_unknown", 4242)
	key := deviceKey(c.device.ID, c.device.Route)
	s := &supervisorConnection{device: c.device, seen: time.Now(), status: protocol.UpdaterStatus{Available: true, State: "ready", RecoveryReady: true}, out: make(chan protocol.Job, 1)}
	h.updaters = map[string]*supervisorConnection{key: s}
	h.conns[key] = c
	req := job.Request
	req.RequestID = ID()
	req.Operation, req.Executable, req.QueueIfOffline, req.TimeoutMS, req.Recover = "agent.update", "", false, 30000, true
	w := apiRequest(t, h, "/v1/jobs", req, true)
	if w.Code != 202 {
		t.Fatalf("supervisor blocked by unrelated retained work: %d %s", w.Code, w.Body.String())
	}
	var update protocol.Job
	if err := json.Unmarshal(w.Body.Bytes(), &update); err != nil {
		t.Fatal(err)
	}
	if got := <-s.out; !got.Supervisor || got.ID != update.ID {
		t.Fatal("update did not use independent supervisor")
	}
	if w = apiRequest(t, h, "/v1/jobs", req, true); w.Code != 200 {
		t.Fatal("same request did not recover its durable update")
	}
	if len(s.out) != 0 {
		t.Fatal("update was delivered twice")
	}
	if retained, err := h.loadJob("seed-job-4242-0"); err != nil || retained.State != "outcome_unknown" {
		t.Fatal("protected work was discarded", err)
	}
}

func TestSupervisorMTLSStreamDoesNotMakeExecutorOnline(t *testing.T) {
	h, c, j := recoveryFixture(t)
	cc := mtlsStreamsFixture(t, h, c.device.ID, c.device.Route)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := protocol.Connect(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	d := c.device
	d.Updater = &protocol.UpdaterStatus{Available: true, State: "ready", RecoveryReady: true}
	if err = protocol.Send(stream, protocol.Message{Kind: "supervisor-hello", Device: &d}); err != nil {
		t.Fatal(err)
	}
	welcome, err := protocol.Recv(stream)
	if err != nil || welcome.Kind != "supervisor-welcome" {
		t.Fatal(welcome, err)
	}
	var devices []protocol.Device
	response := apiGet(t, h, "/v1/devices", true)
	if err = json.Unmarshal(response.Body.Bytes(), &devices); err != nil {
		t.Fatal(response.Body.String())
	}
	if len(devices) != 1 || devices[0].Online || devices[0].Updater == nil || !devices[0].Updater.Independent {
		t.Fatal("executor status conflated with supervisor", devices)
	}
	req := j.Request
	req.Operation = "agent.update"
	req.Executable = ""
	req.QueueIfOffline = false
	req.TimeoutMS = 30000
	req.Recover = true
	response = apiRequest(t, h, "/v1/jobs", req, true)
	if response.Code != 202 {
		t.Fatal(response.Body.String())
	}
	message, err := protocol.Recv(stream)
	if err != nil || message.Kind != "supervisor-update" || message.Job == nil {
		t.Fatal(message, err)
	}
	// A revoked enrollment cannot continue reporting or accepting updates.
	h.mu.Lock()
	revoked, _ := h.loadDevice(d.ID, d.Route)
	revoked.Revoked = true
	_ = h.saveDevice(revoked)
	h.mu.Unlock()
	if err = protocol.Send(stream, protocol.Message{Kind: "supervisor-status", Epoch: welcome.Epoch, Device: &d}); err != nil {
		t.Fatal(err)
	}
	if _, err = protocol.Recv(stream); err == nil {
		t.Fatal("revoked supervisor remained connected")
	}
	got, err := h.loadJob(message.Job.ID)
	if err != nil || got.State != "outcome_unknown" || !got.RecoveryPending {
		t.Fatal("lost delivery claimed known outcome", got, err)
	}
}

func TestInstallationUpdateUsesOnlyAuthorizedManager(t *testing.T) {
	h, c, j := recoveryFixture(t)
	key := deviceKey(c.device.ID, c.device.Route)
	c.device.Capabilities = append(c.device.Capabilities, "installation.update")
	if err := h.saveDevice(c.device); err != nil {
		t.Fatal(err)
	}
	c.ready = true
	c.lastReceived = time.Now()
	h.conns[key] = c
	legacy := &supervisorConnection{device: c.device, seen: time.Now(), status: protocol.UpdaterStatus{Available: true, State: "ready"}, out: make(chan protocol.Job, 1)}
	h.updaters = map[string]*supervisorConnection{key: legacy}
	req := j.Request
	req.Operation = "agent.update"
	req.Executable = ""
	req.QueueIfOffline = false
	req.TimeoutMS = 30000
	if w := apiRequest(t, h, "/v1/jobs", req, true); w.Code != 409 || len(legacy.out) > 0 || h.observedUpdater(c.device) != nil {
		t.Fatal("managed route fell back to an endpoint-only update")
	}
	cc := mtlsStreamsFixture(t, h, c.device.ID, c.device.Route)
	// The fixture creates the enrollment; restore the explicit owner grant.
	h.mu.Lock()
	d, err := h.loadDevice(c.device.ID, c.device.Route)
	if err == nil {
		d.Capabilities = append(d.Capabilities, "installation.update")
		err = h.saveDevice(d)
	}
	delete(h.updaters, key)
	h.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := protocol.Connect(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	d.Updater = &protocol.UpdaterStatus{State: "ready", Available: true}
	if err = protocol.Send(stream, protocol.Message{Kind: "installation-hello", Device: &d}); err != nil {
		t.Fatal(err)
	}
	if welcome, e := protocol.Recv(stream); e != nil || welcome.Kind != "supervisor-welcome" {
		t.Fatal(welcome.Kind, e)
	}
	w := apiRequest(t, h, "/v1/jobs", req, true)
	if w.Code != 202 {
		t.Fatal(w.Body.String())
	}
	msg, e := protocol.Recv(stream)
	if e != nil || msg.Job == nil || !msg.Job.InstallationUpdate || !msg.Job.Supervisor {
		t.Fatal("missing installation dispatch", e)
	}
	status := protocol.UpdaterStatus{State: "ready", Available: true, AttemptID: msg.Job.ID, Result: "updated"}
	h.mu.Lock()
	err = h.supervisorStatus(legacy, &status)
	got, loadErr := h.loadJob(msg.Job.ID)
	h.mu.Unlock()
	if err != nil || loadErr != nil || protocol.Terminal(got.State) {
		t.Fatal("legacy channel settled installation work")
	}
	d.Updater = &status
	if err = protocol.Send(stream, protocol.Message{Kind: "supervisor-status", Epoch: msg.Epoch, Device: &d}); err != nil {
		t.Fatal(err)
	}
	for {
		h.mu.Lock()
		got, err = h.loadJob(msg.Job.ID)
		h.mu.Unlock()
		if err == nil && got.State == "succeeded" && got.Request.RequestID == req.RequestID {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing retained installation receipt", got.State, err)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestSupervisorRejectsChangedIdentityAndIgnoresLegacyReceipt(t *testing.T) {
	h, c, j := recoveryFixture(t)
	cc := mtlsStreamsFixture(t, h, c.device.ID, c.device.Route)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stream, err := protocol.Connect(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	d := c.device
	d.ID = "another-device"
	d.Updater = &protocol.UpdaterStatus{Available: true, State: "ready"}
	_ = protocol.Send(stream, protocol.Message{Kind: "supervisor-hello", Device: &d})
	if _, err = protocol.Recv(stream); err == nil {
		t.Fatal("certificate targeted another device")
	}
	if err = h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	s := &supervisorConnection{device: c.device}
	if err = h.supervisorStatus(s, &protocol.UpdaterStatus{State: "ready", AttemptID: j.ID, Result: "updated"}); err != nil {
		t.Fatal("legacy attempt blocked bootstrap", err)
	}
	got, _ := h.loadJob(j.ID)
	if got.State != j.State {
		t.Fatal("legacy job settled through new channel")
	}
}
