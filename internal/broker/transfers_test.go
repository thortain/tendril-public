package broker

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestExpiredTransferSweepReleasesCursorBeforeDeleting(t *testing.T) {
	h := fixture(t)
	now := time.Now().UTC()
	for i, state := range []string{"succeeded", "staged", "staged"} {
		id := fmt.Sprintf("retention-%d", i)
		expires := now.Add(-time.Hour)
		if i == 2 {
			expires = now.Add(time.Hour)
		}
		tr := protocol.Transfer{ID: id, RequestID: id, Digest: id, State: state, Expires: expires}
		if e := h.saveTransfer(tr); e != nil {
			t.Fatal(e)
		}
		h.transferOffsets[id] = 10
		gateFor(id)
	}
	done := make(chan error, 1)
	go func() { _, _, e := h.SweepRetention(); done <- e }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		// Release a regression's blocked DELETE before fixture cleanup.
		h.db.Close()
		<-done
		t.Fatal("retention waited on its own open cursor")
	}
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("retention-%d", i)
		if _, _, e := h.loadTransfer(id); e == nil {
			t.Fatalf("expired transfer retained: %s", id)
		}
		if _, ok := h.transferOffsets[id]; ok {
			t.Fatalf("expired progress retained: %s", id)
		}
	}
	if _, _, e := h.loadTransfer("retention-2"); e != nil {
		t.Fatalf("active transfer removed: %v", e)
	}
}

func TestExpiredCompletedTransferWaitsForBusyGate(t *testing.T) {
	h := fixture(t)
	id := "expired-busy-fixture"
	tr := protocol.Transfer{ID: id, RequestID: id, Digest: id, State: "succeeded", Expires: time.Now().Add(-time.Hour)}
	if err := h.saveTransfer(tr); err != nil {
		t.Fatal(err)
	}
	g := gateFor(id)
	tmu.Lock()
	g.busy = true
	tmu.Unlock()
	defer func() { tmu.Lock(); delete(tgates, id); tmu.Unlock() }()
	if _, _, err := h.SweepRetention(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.loadTransfer(id); err != nil {
		t.Fatal("busy receipt deleted", err)
	}
	tmu.Lock()
	g.busy = false
	tmu.Unlock()
	if _, _, err := h.SweepRetention(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.loadTransfer(id); err == nil {
		t.Fatal("idle expired receipt retained")
	}
}

func TestTransferAdmissionReservesActiveSlotAndKeepsCompletedHistory(t *testing.T) {
	h := fixture(t)
	d := protocol.Device{ID: "transfer-device", Route: "native", Profile: "operator", Capabilities: []string{"transfer"}}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	c := &connection{device: d, ready: true, lastReceived: time.Now().UTC(), out: make(chan protocol.Message, 2)}
	h.conns[deviceKey(d.ID, d.Route)] = c
	for i := 0; i < 39; i++ {
		id := fmt.Sprintf("capacity-%d", i)
		state := "succeeded"
		if i >= 20 {
			state = "staged"
		}
		if e := h.saveTransfer(protocol.Transfer{ID: id, RequestID: id, Digest: id, State: state, Expires: time.Now().Add(time.Hour)}); e != nil {
			t.Fatal(e)
		}
	}
	body := transferOpenBody{RequestID: "last-slot", DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Direction: "upload", Path: "/target.bin", WriteMode: "create"}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- apiRequest(t, h, "/v1/transfers", body, true) }()
	var open protocol.Message
	select {
	case open = <-c.out:
	case w := <-done:
		t.Fatalf("completed history wrongly consumed active quota: %d %s", w.Code, w.Body.String())
	case <-time.After(3 * time.Second):
		t.Fatal("open was not dispatched")
	}
	other := body
	other.RequestID = "over-capacity"
	if w := apiRequest(t, h, "/v1/transfers", other, true); w.Code != 429 || !strings.Contains(w.Body.String(), "20 concurrent") {
		t.Fatalf("pending open did not reserve quota: %d %s", w.Code, w.Body.String())
	}
	if w := apiRequest(t, h, "/v1/transfers", body, true); w.Code != 409 || !strings.Contains(w.Body.String(), "TRANSFER_BUSY") {
		t.Fatalf("duplicate in-flight open was not gated: %d %s", w.Code, w.Body.String())
	}
	ack := *open.Transfer
	ack.State = "staged"
	routeTransferAck(protocol.Message{Kind: "transfer-ack", Transfer: &ack})
	select {
	case w := <-done:
		if w.Code != 202 {
			t.Fatalf("reserved open failed: %d %s", w.Code, w.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("acknowledged open did not finish")
	}
}

func TestFinalTransferReceiptReplaysWithoutEndpoint(t *testing.T) {
	h := fixture(t)
	tr := protocol.Transfer{ID: "completed-transfer", RequestID: "original-transfer", Digest: "digest", State: "succeeded", Size: 17, Offset: 17, Expires: time.Now().Add(time.Hour)}
	if e := h.saveTransfer(tr); e != nil {
		t.Fatal(e)
	}
	w := apiRequest(t, h, "/v1/transfers/"+tr.ID+"/final", nil, true)
	var got protocol.Transfer
	if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil || w.Code != 200 || got.ID != tr.ID || got.RequestID != tr.RequestID || got.State != tr.State || got.Offset != tr.Offset || !got.Expires.Equal(tr.Expires) {
		t.Fatalf("lost final reply was not recovered while endpoint offline: %d %+v %v", w.Code, got, e)
	}
}
