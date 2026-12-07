package broker

import (
	"github.com/thortain/tendril-public/internal/protocol"
	"testing"
	"time"
)

func TestExpiredIssuedUpdateReconcilesWithoutRedispatch(t *testing.T) {
	h, c, j := recoveryFixture(t)
	now := time.Now().UTC()
	j.Request.Operation = "agent.update"
	j.Request.Executable = ""
	j.Request.QueueIfOffline = false
	j.Digest = protocol.Digest(j.Request)
	j.State = "queued"
	j.Seq = 0
	j.DispatchState = "issued"
	j.Expires = now.Add(-time.Second)
	if err := h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	if err := h.settleExpiredUpdates(now); err != nil {
		t.Fatal(err)
	}
	got, err := h.loadJob(j.ID)
	if err != nil || got.State != "outcome_unknown" || !got.RecoveryPending {
		t.Fatalf("issued outcome lost: %+v %v", got, err)
	}
	if err = h.dispatch(c); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-c.out:
		t.Fatalf("redispatched: %+v", msg)
	default:
	}
	j.State = "succeeded"
	j.Seq = 1
	if err = h.record(c, j); err != nil {
		t.Fatal(err)
	}
	got, err = h.loadJob(j.ID)
	if err != nil || got.State != "succeeded" || got.RecoveryPending {
		t.Fatalf("late retained observation lost: %+v %v", got, err)
	}
}
