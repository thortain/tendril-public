package autoupdate

import (
	"github.com/thortain/tendril-public/internal/updatecontrol"
	"testing"
	"time"
)

func TestDashboardAttemptSurvivesInterruptionWithoutReplay(t *testing.T) {
	c := Config{StateDir: t.TempDir()}
	now := time.Now().UTC()
	signal := updatecontrol.Signal{JobID: "0123456789abcdef0123456789abcdef", Expires: now.Add(time.Minute)}
	a, err := c.recoverAttempts()
	if err != nil {
		t.Fatal(err)
	}
	if !a.consume(signal, now) {
		t.Fatal("first signal refused")
	}
	if err = c.saveAttempts(a); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after the durable consume but before the update result.
	resumed, err := c.recoverAttempts()
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Last == nil || resumed.Last.AttemptID != signal.JobID || resumed.Last.Result != "unknown" {
		t.Fatalf("lost interrupted outcome: %+v", resumed.Last)
	}
	if resumed.consume(signal, now.Add(time.Second)) {
		t.Fatal("interrupted attempt would replay")
	}
	again, err := c.recoverAttempts()
	if err != nil || again.Last.Result != "unknown" {
		t.Fatalf("unknown outcome not durable: %+v %v", again.Last, err)
	}
	second := updatecontrol.Signal{JobID: "fedcba9876543210fedcba9876543210", Expires: now.Add(time.Minute)}
	if !again.consume(second, now) {
		t.Fatal("second signal refused")
	}
	again.Last.State = "ready"
	again.Last.Result = "updated"
	again.Last.CheckedAt = now
	if err = c.saveAttempts(again); err != nil {
		t.Fatal(err)
	}
	complete, err := c.recoverAttempts()
	if err != nil || complete.Last.AttemptID != second.JobID || complete.Last.Result != "updated" {
		t.Fatalf("completed result lost: %+v %v", complete.Last, err)
	}

}
