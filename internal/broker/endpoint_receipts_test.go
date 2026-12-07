package broker

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestReceiptAndFreshnessOverAuthenticatedStream(t *testing.T) {
	h, _, j := recoveryFixture(t)
	cc := mtlsStreamsFixture(t, h, j.Request.DeviceID, j.Request.Route)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	stream, err := protocol.Connect(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	d := protocol.Device{ID: j.Request.DeviceID, Route: j.Request.Route, Profile: j.Request.Profile}
	if err := protocol.Send(stream, protocol.Message{Kind: "hello", Device: &d}); err != nil {
		t.Fatal(err)
	}
	welcome, err := protocol.Recv(stream)
	if err != nil || !welcome.JournalReceipts {
		t.Fatal("receipt negotiation", err)
	}
	j.State = "succeeded"
	j.Seq = 3
	j.Result.Stdout = []byte("observed output")
	receipt := protocol.ResultReceipt(j)
	send := func(kind string, job *protocol.Job) {
		t.Helper()
		if err := protocol.Send(stream, protocol.Message{Kind: kind, Epoch: welcome.Epoch, Job: job}); err != nil {
			t.Fatal(err)
		}
	}
	ack := func() {
		t.Helper()
		m, err := protocol.Recv(stream)
		if err != nil || m.Kind != "ack" || m.JobID != j.ID {
			t.Fatal("receipt ack", m.Kind, err)
		}
	}
	send("record", &receipt)
	ack()
	key := deviceKey(d.ID, d.Route)
	h.mu.Lock()
	online := h.conns[key].online(time.Now())
	h.mu.Unlock()
	if online {
		t.Fatal("unready receipt replay marked online")
	}
	send("ready", nil)
	send("heartbeat", nil)
	send("record", &receipt)
	ack()
	h.mu.Lock()
	c := h.conns[key]
	online = c.online(time.Now())
	observed := c.lastReceived
	c.lastReceived = observed.Add(-2 * endpointSilenceLimit)
	expired := c.lastReceived
	h.mu.Unlock()
	if !online {
		t.Fatal("valid traffic did not establish ready state")
	}
	w := apiGet(t, h, "/v1/devices", true)
	var devices []protocol.Device
	json.Unmarshal(w.Body.Bytes(), &devices)
	if len(devices) != 1 || devices[0].Online || !devices[0].LastSeen.Equal(expired) {
		t.Fatal("silent stream still advertised online")
	}
	if _, err := protocol.Recv(stream); err == nil {
		t.Fatal("silent stream not retired by watchdog")
	}
	h.mu.Lock()
	saved, err := h.loadDevice(d.ID, d.Route)
	h.mu.Unlock()
	if err != nil || !saved.LastSeen.Equal(expired) {
		t.Fatal("disconnect refreshed last seen", err)
	}
	// A fresh connection can reconcile the same receipt without executable work.
	stream, err = protocol.Connect(ctx, cc)
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.Send(stream, protocol.Message{Kind: "hello", Device: &d}); err != nil {
		t.Fatal(err)
	}
	welcome, err = protocol.Recv(stream)
	if err != nil {
		t.Fatal(err)
	}
	send("record", &receipt)
	ack()
	send("ready", nil)
	send("record", &receipt)
	ack()
	h.mu.Lock()
	online = h.conns[key].online(time.Now())
	h.mu.Unlock()
	if !online {
		t.Fatal("reconnected receipt stream not ready")
	}
}

func TestEndpointReceiptRestoreRetryAliasAndRestart(t *testing.T) {
	h, c, j := recoveryFixture(t)
	j.State = "succeeded"
	j.Seq = 3
	j.Result.Stdout = []byte("original private output")
	response := apiRequest(t, h, "/v1/jobs", j.Request, true)
	var placeholder protocol.Job
	if err := json.Unmarshal(response.Body.Bytes(), &placeholder); err != nil || response.Code != 202 {
		t.Fatal("placeholder", err, response.Code)
	}
	receipt := protocol.ResultReceipt(j)
	if err := h.record(c, receipt); err != nil {
		t.Fatal(err)
	}
	<-c.out
	for _, id := range []string{j.ID, placeholder.ID} {
		got, err := h.loadJob(id)
		if err != nil || !got.HistoryPruned || got.ID != j.ID || got.State != "succeeded" || got.RecoveryPending {
			t.Fatal("restore lost terminal receipt", err)
		}
	}
	for _, in := range []protocol.Job{j, receipt} {
		if err := h.record(c, in); err != nil {
			t.Fatal("replay", err)
		}
		<-c.out
	}
	if err := h.dispatch(c); err != nil {
		t.Fatal(err)
	}
	if len(c.out) != 0 {
		t.Fatal("receipt dispatched executable work")
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	h, err := Open(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	response = apiRequest(t, h, "/v1/jobs", j.Request, true)
	var got protocol.Job
	json.Unmarshal(response.Body.Bytes(), &got)
	if response.Code != 200 || got.ID != j.ID || !got.HistoryPruned || strings.Contains(response.Body.String(), "original private output") {
		t.Fatal("retry lost identity or retained output")
	}
	changed := receipt
	changed.ResultDigest = strings.Repeat("0", 64)
	if err := h.record(c, changed); err == nil {
		t.Fatal("conflicting receipt accepted")
	}
	changed = receipt
	changed.State = "failed"
	if err := h.record(c, changed); err == nil {
		t.Fatal("forged outcome with retained hash accepted")
	}
}

func TestEndpointReceiptCannotReplaceFullResultOrUnknownEvidence(t *testing.T) {
	h, c, j := recoveryFixture(t)
	j.State = "succeeded"
	j.Seq = 3
	j.Result.Stdout = []byte("keep full output")
	if err := h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	r := protocol.ResultReceipt(j)
	if err := h.record(c, r); err != nil {
		t.Fatal(err)
	}
	<-c.out
	got, _ := h.loadJob(j.ID)
	if got.HistoryPruned || string(got.Result.Stdout) != "keep full output" {
		t.Fatal("receipt discarded broker result")
	}
	r.Result.ExitCode = new(int)
	*r.Result.ExitCode = 42
	if err := h.record(c, r); err == nil {
		t.Fatal("changed compact summary accepted")
	}
	r = protocol.ResultReceipt(j)
	r.State = "outcome_unknown"
	if err := h.record(c, r); err == nil {
		t.Fatal("unknown evidence compacted")
	}
	// An older broker snapshot of the same issued job may be reconciled with
	// the retained terminal receipt without dispatch or a new request ID.
	j.State = "running"
	j.Seq = 2
	j.Result = protocol.Result{}
	if err := h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	r.State = "succeeded"
	if err := h.record(c, r); err != nil {
		t.Fatal(err)
	}
	<-c.out
	got, _ = h.loadJob(j.ID)
	if !got.HistoryPruned || got.State != "succeeded" {
		t.Fatal("prior broker snapshot not reconciled")
	}
}

func TestDeviceReadsDoNotRefreshStaleTraffic(t *testing.T) {
	h, c, _ := recoveryFixture(t)
	c.ready = true
	c.lastReceived = time.Now().UTC().Add(-2 * endpointSilenceLimit)
	h.conns[deviceKey(c.device.ID, c.device.Route)] = c
	for i := 0; i < 2; i++ {
		w := apiGet(t, h, "/v1/devices", true)
		var ds []protocol.Device
		if err := json.Unmarshal(w.Body.Bytes(), &ds); err != nil || len(ds) != 1 {
			t.Fatal(err)
		}
		if ds[0].Online || !ds[0].LastSeen.Equal(c.lastReceived) {
			t.Fatal("read manufactured endpoint traffic")
		}
	}
	c.lastReceived = time.Now().UTC()
	if !c.online(time.Now()) {
		t.Fatal("fresh ready endpoint offline")
	}
	c.ready = false
	if c.online(time.Now()) {
		t.Fatal("incomplete replay marked online")
	}
}
