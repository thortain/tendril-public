package broker

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Full results and pending-result reservations share the original envelope.
// Settled history can release it without forgetting the request identity.

func quotaDevice(t *testing.T, h *Host) protocol.Device {
	t.Helper()
	d := protocol.Device{ID: "quota-device", Name: "quota", Route: "native", Profile: "operator", Capabilities: []string{"exec"}, LastSeen: time.Now().UTC()}
	if e := h.saveDevice(d); e != nil {
		t.Fatal(e)
	}
	return d
}

func seedJobs(t *testing.T, h *Host, n int, state string, offset int) {
	t.Helper()
	now := time.Now().UTC()
	for i := 0; i < n; i++ {
		r := protocol.Request{Version: protocol.Version, RequestID: fmt.Sprintf("seed-%d-%d", offset, i), DeviceID: "quota-device", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: fmt.Sprintf("seed-job-%d-%d", offset, i), Request: r, Digest: protocol.Digest(r), State: state, Created: now, Updated: now}
		if e := h.saveJob(j); e != nil {
			t.Fatal(e)
		}
	}
}

func submitNew(t *testing.T, h *Host, id string) (int, string) {
	t.Helper()
	r := protocol.Request{Version: protocol.Version, RequestID: id, DeviceID: "quota-device", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000, QueueIfOffline: true}
	w := apiRequest(t, h, "/v1/jobs", r, true)
	return w.Code, w.Body.String()
}

func TestAdmissionReclaimsCompletedHistoryAtJobCountCeiling(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	seedJobs(t, h, 999, "succeeded", 1)
	if code, body := submitNew(t, h, "at-1000th-slot"); code != 202 {
		t.Fatalf("the 1000th stored job should admit, got %d: %s", code, body)
	}
	code, body := submitNew(t, h, "past-count-ceiling")
	if code != 202 {
		t.Fatalf("completed history blocked new work: %d: %s", code, body)
	}
	capacity, err := h.jobCapacity()
	if err != nil || capacity.FullRecords != 1000 || capacity.Receipts != 1 || capacity.RecordLimit != 1000 {
		t.Fatalf("admission changed the bound or lost receipt: %+v %v", capacity, err)
	}
}

func TestAdmissionProjectsLiveJobsAgainstTheMemoryCeiling(t *testing.T) {
	h := fixture(t)
	quotaDevice(t, h)
	// 63 live (running) jobs project to (63+1)*2 MiB = 128 MiB reached only at
	// the 64th; one below the ceiling must still admit, and small stored rows
	// must NOT imply unlimited headroom - the projection is per live job.
	seedJobs(t, h, 62, "running", 3)
	if code, body := submitNew(t, h, "under-memory-projection"); code != 202 {
		t.Fatalf("63 projected live jobs should admit, got %d: %s", code, body)
	}
	// The successful submission is the 63rd pending job. The immediately
	// following submit projects a 64th and must be refused at 128 MiB.
	code, body := submitNew(t, h, "at-memory-projection")
	if code != 409 || !strings.Contains(body, "RESOURCE_LIMIT: broker protected job bytes") {
		t.Fatalf("the projection must refuse before over-committing memory, got %d: %s", code, body)
	}
	// Terminal states are not budgeted: closing live work frees the envelope.
	var states []string
	rows, e := h.db.Query("SELECT data FROM jobs WHERE json_extract(data,'$.state')='running'")
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var b []byte
		if e := rows.Scan(&b); e != nil {
			t.Fatal(e)
		}
		var j protocol.Job
		if e := json.Unmarshal(b, &j); e != nil {
			t.Fatal(e)
		}
		states = append(states, j.ID)
	}
	rows.Close()
	for _, id := range states {
		j, e := h.loadJob(id)
		if e != nil {
			t.Fatal(e)
		}
		j.State = "succeeded"
		j.Updated = time.Now().UTC()
		if e := h.saveJob(j); e != nil {
			t.Fatal(e)
		}
	}
	if code, body := submitNew(t, h, "after-reconcile"); code != 202 {
		t.Fatalf("reconciled live jobs must release the projection, got %d: %s", code, body)
	}
}
