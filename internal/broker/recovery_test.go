package broker

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func recoveryFixture(t *testing.T) (*Host, *connection, protocol.Job) {
	t.Helper()
	h := fixture(t)
	d := protocol.Device{ID: ID(), Route: "native", Profile: "operator", Capabilities: []string{"exec"}}
	if err := h.saveDevice(d); err != nil {
		t.Fatal(err)
	}
	r := protocol.Request{Version: protocol.Version, RequestID: ID(), DeviceID: d.ID, Route: d.Route, Profile: d.Profile, Operation: "exec", Executable: "fixture", TimeoutMS: 1000, QueueIfOffline: true}
	j := protocol.Job{ID: ID(), Request: r, Digest: protocol.Digest(r), State: "running", Seq: 2, Created: time.Now().UTC(), Updated: time.Now().UTC()}
	return h, &connection{device: d, out: make(chan protocol.Message, 8)}, j
}

func TestRecoveryReconcilesNeverIssuedRetryWithoutDispatch(t *testing.T) {
	h, c, j := recoveryFixture(t)
	response := apiRequest(t, h, "/v1/jobs", j.Request, true)
	if response.Code != 202 {
		t.Fatalf("offline retry: %d %s", response.Code, response.Body.String())
	}
	var placeholder protocol.Job
	if err := json.Unmarshal(response.Body.Bytes(), &placeholder); err != nil {
		t.Fatal(err)
	}
	if err := h.record(c, j); err != nil {
		t.Fatal(err)
	}
	ack := <-c.out
	if ack.Kind != "ack" || ack.JobID != j.ID || ack.Seq != j.Seq {
		t.Fatalf("wrong recovery acknowledgment: %+v", ack)
	}
	for _, id := range []string{j.ID, placeholder.ID} {
		got, err := h.loadJob(id)
		if err != nil || got.ID != j.ID || got.State != "outcome_unknown" || !got.RecoveryPending || got.DispatchState != "recovered" {
			t.Fatalf("lost original identity or quarantine: %+v %v", got, err)
		}
	}
	if err := h.record(c, j); err != nil {
		t.Fatalf("identical replay rejected: %v", err)
	}
	<-c.out
	if err := h.dispatch(c); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-c.out:
		t.Fatalf("recovery dispatched work: %+v", m)
	default:
	}
	response = apiRequest(t, h, "/v1/jobs", j.Request, true)
	var retry protocol.Job
	if err := json.Unmarshal(response.Body.Bytes(), &retry); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || retry.ID != j.ID {
		t.Fatalf("resubmission created work: %d %+v", response.Code, retry)
	}
	j.State, j.Seq, j.Result.Stdout = "succeeded", 3, []byte("original completion")
	if err := h.record(c, j); err != nil {
		t.Fatal(err)
	}
	<-c.out
	// Read through the actual API using the replacement ID previously returned
	// to the client. It resolves to the original ID and its later completion.
	response = apiGet(t, h, "/v1/jobs/"+placeholder.ID, true)
	retry = protocol.Job{}
	if err := json.Unmarshal(response.Body.Bytes(), &retry); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || retry.ID != j.ID || retry.RecoveryPending || retry.State != "succeeded" || string(retry.Result.Stdout) != "original completion" {
		t.Fatalf("late result not retained: %+v", retry)
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.loadJob(placeholder.ID); err != nil || got.ID != j.ID || got.State != "succeeded" {
		t.Fatalf("alias/result lost across restart: %+v %v", got, err)
	}
}

func TestRecoveryRefusesPossiblyIssuedRequestCollision(t *testing.T) {
	h, c, j := recoveryFixture(t)
	old := j
	old.ID, old.State, old.Seq, old.DispatchState = ID(), "queued", 0, "issued"
	if err := h.saveJob(old); err != nil {
		t.Fatal(err)
	}
	if err := h.record(c, j); err == nil || !strings.Contains(err.Error(), "RECOVERY_REQUEST_CONFLICT") {
		t.Fatalf("ambiguous collision accepted: %v", err)
	}
	if _, err := h.loadJob(j.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("partial recovery commit: %v", err)
	}
	if got, err := h.loadJob(old.ID); err != nil || got.DispatchState != "issued" {
		t.Fatal("possibly issued history was replaced")
	}
	if len(c.out) != 0 {
		t.Fatal("uncommitted recovery was acknowledged")
	}
}

func TestRecoveryAllowanceIsSeparateBoundedAndDoesNotEvictPending(t *testing.T) {
	h, c, j := recoveryFixture(t)
	tx, err := h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 0; i < recoveryRecordLimit; i++ {
		ordinary := j
		ordinary.ID, ordinary.Request.RequestID, ordinary.State, ordinary.DispatchState = ID(), ID(), "queued", "never"
		ordinary.Digest = protocol.Digest(ordinary.Request)
		b, _ := json.Marshal(ordinary)
		if _, err := tx.Exec("INSERT INTO jobs(k,request_id,digest,data) VALUES(?,?,?,?)", ordinary.ID, ordinary.Request.RequestID, ordinary.Digest, b); err != nil {
			t.Fatal(err)
		}
		if i == recoveryRecordLimit-1 {
			continue
		}
		recovered := recoveredRecord(ordinary)
		recovered.ID, recovered.Request.RequestID = ID(), ID()
		recovered.Digest = protocol.Digest(recovered.Request)
		b, _ = json.Marshal(recovered)
		if _, err := tx.Exec("INSERT INTO jobs(k,request_id,digest,data) VALUES(?,?,?,?)", recovered.ID, recovered.Request.RequestID, recovered.Digest, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := h.record(c, j); err != nil {
		t.Fatalf("full admission pool blocked reserved recovery slot: %v", err)
	}
	<-c.out
	extra := j
	extra.ID, extra.Request.RequestID = ID(), ID()
	extra.Digest = protocol.Digest(extra.Request)
	if err := h.record(c, extra); err == nil || !strings.Contains(err.Error(), "RECOVERY_LIMIT") {
		t.Fatalf("recovery limit missed: %v", err)
	}
	if len(c.out) != 0 {
		t.Fatal("over-limit record was acknowledged")
	}
	if _, _, err := h.SweepRetention(); err != nil {
		t.Fatal(err)
	}
	if got, err := h.loadJob(j.ID); err != nil || !got.RecoveryPending {
		t.Fatal("recovery was immediately evicted by ordinary count cap")
	}
	j.Seq, j.State = 3, "succeeded"
	if err := h.record(c, j); err != nil {
		t.Fatalf("full recovery pool blocked existing completion: %v", err)
	}
}
