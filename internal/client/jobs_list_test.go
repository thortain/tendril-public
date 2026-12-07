package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

// TestListJobsEncodesFiltersAndSurfacesBrokerRefusals pins that the job-history
// client is an honest transport for GET /v1/jobs: it sends only the filters it
// was given so broker defaults apply, escapes values instead of splicing them
// into a query string, never sends a zero limit that would replace the default
// page size with an invalid one, does not invent its own state validation (the
// broker's refusal token has to reach the caller), and keeps the envelope's
// counts because a filtered page is checked against them.
func TestListJobsEncodesFiltersAndSurfacesBrokerRefusals(t *testing.T) {
	hits := 0
	var lastQuery string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		lastQuery = r.URL.RawQuery
		if r.URL.Path != "/v1/jobs" {
			http.Error(w, "unexpected path "+r.URL.Path, 500)
			return
		}
		if r.URL.Query().Get("state") == "attantion" {
			// The broker's own refusal for a near-miss aggregate spelling.
			w.WriteHeader(400)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "unknown job state"})
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.JobList{
			Jobs: []protocol.JobSummary{
				{ID: "job-failed", DeviceID: "dev & a", Route: "termux", State: "failed"},
				{ID: "job-ok", DeviceID: "dev & a", Route: "native", State: "succeeded"},
			},
			Total:  2,
			Offset: 0,
			Limit:  50,
			Counts: protocol.JobCounts{Total: 2, Active: 0, Succeeded: 1, Attention: 1},
		})
	}))
	defer s.Close()
	c := &Client{URL: s.URL, HTTP: s.Client()}
	ctx := context.Background()

	// No filters: no query at all, so the broker's defaults (limit 50, newest
	// first, every state) apply instead of an empty-string match.
	page, e := c.ListJobs(ctx, JobListFilter{})
	if e != nil {
		t.Fatal(e)
	}
	if page.Total != 2 || len(page.Jobs) != 2 {
		t.Fatalf("envelope lost its page: %+v", page)
	}
	if page.Counts != (protocol.JobCounts{Total: 2, Active: 0, Succeeded: 1, Attention: 1}) {
		t.Fatalf("global counts lost in decoding: %+v", page.Counts)
	}

	// Every filter present, values intact through escaping rather than string
	// splicing: an device id containing & and a space must arrive whole, and a
	// non-zero limit of 1 must be sent (a dropped 1 would silently become 50).
	page, e = c.ListJobs(ctx, JobListFilter{DeviceID: "dev & a", Route: "termux", State: "attention", RequestID: "req & 7", Since: "2026-10-31T09:00:00Z", Until: "2026-10-31T10:00:00+10:00", Limit: 1, Offset: 3})
	if e != nil {
		t.Fatal(e)
	}
	q, e := url.ParseQuery(lastQuery)
	if e != nil {
		t.Fatal(e)
	}
	for key, want := range map[string]string{"device_id": "dev & a", "route": "termux", "state": "attention", "request_id": "req & 7", "since": "2026-10-31T09:00:00Z", "until": "2026-10-31T10:00:00+10:00", "limit": "1", "offset": "3"} {
		if q.Get(key) != want {
			t.Fatalf("filter %s sent as %q want %q (full query %q)", key, q.Get(key), want, lastQuery)
		}
	}
	if len(q) != 8 {
		t.Fatalf("unexpected extra parameters in %q", lastQuery)
	}

	// A limit of zero is not a request for page size 0: it must be omitted so
	// the broker validates and defaults rather than refusing the whole call.
	if _, e = c.ListJobs(ctx, JobListFilter{State: "attention"}); e != nil {
		t.Fatal(e)
	}
	q, _ = url.ParseQuery(lastQuery)
	if _, present := q["limit"]; present {
		t.Fatalf("zero limit was sent as an explicit page size: %q", lastQuery)
	}
	if q.Get("state") != "attention" || len(q) != 1 {
		t.Fatalf("unfiltered parameters leaked into %q", lastQuery)
	}

	// Near-miss spellings are the broker's decision, not the client's: the
	// refusal must surface verbatim instead of being filtered or retried away.
	_, e = c.ListJobs(ctx, JobListFilter{State: "attantion"})
	if e == nil {
		t.Fatal("client accepted a state the broker refuses")
	}
	if !strings.Contains(e.Error(), "unknown job state") || !strings.Contains(e.Error(), "400") {
		t.Fatalf("broker refusal not surfaced intact: %v", e)
	}

	// Non-vacuity: the assertions above only mean something if the handler ran
	// for each case.
	if hits != 4 {
		t.Fatalf("handler observed %d requests, expected 4; some case never reached the transport", hits)
	}
}
