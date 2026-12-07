package broker

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestCompactedRequestSurvivesRetryReplayAliasAndRestart(t *testing.T) {
	h := fixture(t)
	d := quotaDevice(t, h)
	seedJobs(t, h, 1000, "succeeded", 10)
	old, err := h.loadJob("seed-job-10-0")
	if err != nil {
		t.Fatal(err)
	}
	old.Updated = time.Now().Add(-time.Hour)
	old.Seq = 4
	old.Request.Args = []string{"private command argument"}
	old.Request.Env = map[string]string{"PRIVATE": "private environment"}
	old.Digest = protocol.Digest(old.Request)
	old.Result.Stdout = []byte("original output")
	if err = h.saveJob(old); err != nil {
		t.Fatal(err)
	}
	if _, err = h.db.Exec("INSERT INTO job_aliases(k,job_id) VALUES(?,?)", "old-placeholder", old.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := submitNew(t, h, "after-full-history"); code != 202 {
		t.Fatalf("%d %s", code, body)
	}
	assertReceipt := func(h *Host) {
		t.Helper()
		w := apiRequest(t, h, "/v1/jobs", old.Request, true)
		var got protocol.Job
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || got.ID != old.ID || got.Digest != old.Digest || !got.HistoryPruned || got.State != old.State || !got.Result.Truncated || !strings.Contains(got.Result.Error, "RESULT_PRUNED") {
			t.Fatalf("retry lost original outcome: %d %+v", w.Code, got)
		}
		if len(got.Request.Args) > 0 || len(got.Request.Env) > 0 || len(got.Result.Stdout) > 0 || strings.Contains(w.Body.String(), "private command") {
			t.Fatal("receipt retained full payload")
		}
		if alias, err := h.loadJob("old-placeholder"); err != nil || alias.ID != old.ID || !alias.HistoryPruned {
			t.Fatalf("alias lost: %+v %v", alias, err)
		}
		changed := old.Request
		changed.Args = []string{"different"}
		if w := apiRequest(t, h, "/v1/jobs", changed, true); w.Code != 409 || !strings.Contains(w.Body.String(), "REQUEST_ID_CONFLICT") {
			t.Fatalf("conflict accepted: %d %s", w.Code, w.Body.String())
		}
		w = apiGet(t, h, "/v1/jobs?request_id="+old.Request.RequestID, true)
		var list protocol.JobList
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		if w.Code != 200 || len(list.Jobs) != 1 || list.Jobs[0].ID != old.ID || !list.Jobs[0].HistoryPruned || list.Counts.Total != 1001 {
			t.Fatalf("history lost receipt: %s", w.Body.String())
		}
	}
	assertReceipt(h)
	c := &connection{device: d, out: make(chan protocol.Message, 8)}
	if err = h.record(c, old); err != nil {
		t.Fatal(err)
	}
	if ack := <-c.out; ack.Kind != "ack" || ack.JobID != old.ID || ack.Seq != old.Seq {
		t.Fatalf("bad replay ack %+v", ack)
	}
	if got, _ := h.loadJob(old.ID); !got.HistoryPruned {
		t.Fatal("endpoint replay rehydrated output")
	}
	conflict := old
	conflict.Result.Stdout = []byte("changed output")
	if err = h.record(c, conflict); err == nil || !strings.Contains(err.Error(), "conflicting replay") {
		t.Fatalf("conflicting replay accepted: %v", err)
	}
	conflict = old
	conflict.ID = "different-endpoint-id"
	if err = h.record(c, conflict); err == nil || !strings.Contains(err.Error(), "RECOVERY_REQUEST_CONFLICT") {
		t.Fatalf("request collision accepted: %v", err)
	}
	if len(c.out) != 0 {
		t.Fatal("uncommitted record acknowledged")
	}
	if _, _, err = h.SweepRetention(); err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	assertReceipt(reopened)
	if err = reopened.record(c, old); err != nil {
		t.Fatalf("restart lost replay digest: %v", err)
	}
}

func TestAdmissionReclaimsBytesBelowCountLimit(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	seedJobs(t, h, 62, "running", 20)
	seedJobs(t, h, 7, "succeeded", 21)
	for i := 0; i < 7; i++ {
		id := fmt.Sprintf("seed-job-21-%d", i)
		j, err := h.loadJob(id)
		if err != nil {
			t.Fatal(err)
		}
		j.Result.Content = make([]byte, protocol.MaxContent)
		if err = h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	if code, body := submitNew(t, h, "byte-pressure"); code != 202 {
		t.Fatalf("%d %s", code, body)
	}
	c, err := h.jobCapacity()
	if err != nil || c.Receipts == 0 || c.FullRecords >= jobRecordLimit || c.FullBytes+int64(c.Pending)*pendingJobBytes >= jobByteLimit {
		t.Fatalf("byte budget not reclaimed: %+v %v", c, err)
	}
}

func TestFailedAdmissionPreservesFullHistoryAndUnresolvedEvidence(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	seedJobs(t, h, 1000, "outcome_unknown", 30)
	seedJobs(t, h, 1, "succeeded", 31)
	if code, body := submitNew(t, h, "protected-count"); code != 409 || !strings.Contains(body, "protected job count") {
		t.Fatalf("%d %s", code, body)
	}
	c, err := h.jobCapacity()
	if err != nil || c.Receipts != 0 || c.FullRecords != 1001 {
		t.Fatalf("failed admission partially compacted: %+v %v", c, err)
	}
	j, err := h.loadJob("seed-job-30-0")
	if err != nil {
		t.Fatal(err)
	}
	j.Updated = time.Now().Add(-800 * time.Hour)
	if err = h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.SweepRetention(); err != nil {
		t.Fatal(err)
	}
	if j, err = h.loadJob(j.ID); err != nil || j.HistoryPruned || j.State != "outcome_unknown" {
		t.Fatalf("unknown evidence pruned: %+v %v", j, err)
	}
}

func TestAdmissionAndCompactionCommitTogether(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	seedJobs(t, h, 1000, "succeeded", 40)
	if _, err := h.db.Exec("CREATE TRIGGER reject_new BEFORE INSERT ON jobs WHEN NEW.request_id='reject-new' BEGIN SELECT RAISE(ABORT,'fixture write failure'); END"); err != nil {
		t.Fatal(err)
	}
	if code, _ := submitNew(t, h, "reject-new"); code != 500 {
		t.Fatalf("write error returned %d", code)
	}
	c, err := h.jobCapacity()
	if err != nil || c.Receipts != 0 || c.FullRecords != 1000 {
		t.Fatalf("failed commit lost history: %+v %v", c, err)
	}
}

func TestReceiptBudgetFailsClosedAndExpiresWithoutRenewal(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	seedJobs(t, h, 1000, "succeeded", 50)
	data := `{"updated":"` + time.Now().UTC().Format(time.RFC3339Nano) + `"}` + strings.Repeat(" ", receiptByteLimit)
	if _, err := h.db.Exec("INSERT INTO job_receipts VALUES('budget','budget','digest',?,'record')", []byte(data)); err != nil {
		t.Fatal(err)
	}
	if code, body := submitNew(t, h, "receipt-budget"); code != 409 || !strings.Contains(body, "request receipt capacity") {
		t.Fatalf("%d %s", code, body)
	}
	c, err := h.jobCapacity()
	if err != nil || c.FullRecords != 1000 || c.Receipts != 1 {
		t.Fatalf("budget failure changed evidence: %+v %v", c, err)
	}
	if _, err = h.db.Exec("UPDATE job_receipts SET data=? WHERE k='budget'", []byte(`{"updated":"2000-01-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if code, body := submitNew(t, h, "receipt-budget"); code != 202 {
		t.Fatalf("expired receipt blocked admission: %d %s", code, body)
	}
	if w := apiGet(t, h, "/v1/jobs/capacity", false); w.Code != 401 {
		t.Fatalf("unauthorized capacity status %d", w.Code)
	}
}

func TestPendingRecoveryAndUpdateAcceptanceAreProtected(t *testing.T) {
	now := time.Now().UTC()
	for _, j := range []protocol.Job{
		{State: "running"}, {State: "outcome_unknown"},
		{State: "failed", RecoveryPending: true},
		{State: "succeeded", Request: protocol.Request{Operation: "agent.update"}, Expires: now.Add(time.Minute)},
	} {
		if prunableJob(j, now) {
			t.Fatalf("protected record eligible: %+v", j)
		}
	}
	// A partial/nonterminal snapshot cannot impersonate a retained receipt.
	h, c, j := recoveryFixture(t)
	j.HistoryPruned = true
	if err := h.record(c, j); err == nil {
		t.Fatal("forged receipt accepted")
	}
	if _, err := h.loadJob(j.ID); err == nil || len(c.out) != 0 {
		t.Fatal("forged receipt persisted or acknowledged")
	}
}
