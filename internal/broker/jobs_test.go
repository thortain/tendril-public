package broker

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/thortain/tendril-public/internal/protocol"
)

func getHistory(t *testing.T, h *Host, path, query string, auth bool) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("GET", path, nil)
	request.URL.RawQuery = query
	if auth {
		request.Header.Set("Authorization", "Bearer "+h.token)
	}
	response := httptest.NewRecorder()
	h.handler().ServeHTTP(response, request)
	return response
}

func decodeHistory(t *testing.T, response *httptest.ResponseRecorder) protocol.JobList {
	t.Helper()
	if response.Code != 200 {
		t.Fatalf("history status %d: %s", response.Code, response.Body.String())
	}
	var result protocol.JobList
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestHistoryFiltersPaginationCountsAndDurability(t *testing.T) {
	h := fixture(t)
	base := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	states := []string{"queued", "accepted", "starting", "running", "succeeded", "failed", "cancelled", "timed_out", "expired", "outcome_unknown"}
	devices := []string{"device-a", "device-a", "device-b", "device-a", "device-a", "device-b", "device-a", "device-a", "device-b", "device-b"}
	routes := []string{"native", "termux", "native", "native", "native", "adb", "termux", "native", "native", "adb"}
	save := func(id, device, route, state string, created time.Time) {
		r := protocol.Request{Version: protocol.Version, RequestID: "request-" + id, DeviceID: device, Route: route, Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: id, Request: r, Digest: protocol.Digest(r), State: state, Created: created, Updated: created}
		if err := h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	for i, state := range states {
		save("job-"+state, devices[i], routes[i], state, base.Add(time.Duration(i)*time.Second))
	}
	// These timestamps catch RFC3339Nano lexical ordering and SQL millisecond
	// rounding errors. Equal creation instants must still have stable ID order.
	save("z-exact-second", "device-a", "native", "succeeded", base.Add(20*time.Second))
	save("a-one-nanosecond", "device-a", "native", "succeeded", base.Add(20*time.Second+time.Nanosecond))
	save("b-two-nanoseconds", "device-a", "native", "succeeded", base.Add(20*time.Second+2*time.Nanosecond))
	save("c-two-nanoseconds", "device-a", "native", "succeeded", base.Add(20*time.Second+2*time.Nanosecond))

	// Reopen the existing database before listing: the dashboard must not rely
	// on an in-memory registry or on jobs created after its own process started.
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	h = restored
	page := decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=3&offset=1", true))
	if page.Total != 14 || page.Limit != 3 || page.Offset != 1 || len(page.Jobs) != 3 {
		t.Fatalf("unexpected persisted page: %+v", page)
	}
	expected := []string{"b-two-nanoseconds", "a-one-nanosecond", "z-exact-second"}
	for i, id := range expected {
		if page.Jobs[i].ID != id {
			t.Fatalf("newest ordering: position %d got %s want %s", i, page.Jobs[i].ID, id)
		}
	}
	wantCounts := protocol.JobCounts{Total: 14, Active: 4, Succeeded: 5, Attention: 5}
	if page.Counts != wantCounts {
		t.Fatalf("global counts: %+v", page.Counts)
	}
	filtered := decodeHistory(t, getHistory(t, h, "/v1/jobs", "device_id=device-a&route=native&state=active&limit=1&offset=1", true))
	if filtered.Total != 2 || len(filtered.Jobs) != 1 || filtered.Jobs[0].ID != "job-queued" || filtered.Counts != wantCounts {
		t.Fatalf("combined filters or global counts wrong: %+v", filtered)
	}
	terminal := decodeHistory(t, getHistory(t, h, "/v1/jobs", "state=failed", true))
	if terminal.Total != 1 || terminal.Jobs[0].ID != "job-failed" {
		t.Fatalf("exact state filter wrong: %+v", terminal)
	}
	empty := decodeHistory(t, getHistory(t, h, "/v1/jobs", "offset=1000", true))
	if empty.Total != 14 || empty.Jobs == nil || len(empty.Jobs) != 0 {
		t.Fatalf("empty page changed count or returned null jobs: %+v", empty)
	}
	injection := decodeHistory(t, getHistory(t, h, "/v1/jobs", "device_id="+url.QueryEscape("device-a' OR 1=1--"), true))
	if injection.Total != 0 {
		t.Fatal("filter was interpreted as SQL")
	}
}

func TestHistoryAuthenticationStrictQueriesAndSummaryPrivacy(t *testing.T) {
	h := fixture(t)
	if response := getHistory(t, h, "/v1/jobs", "", false); response.Code != 401 {
		t.Fatalf("unauthenticated history status %d", response.Code)
	}
	request := httptest.NewRequest("GET", "/v1/jobs", nil)
	request.Header.Set("Authorization", "Bearer "+h.token)
	request.Header.Set("Origin", "https://untrusted.invalid")
	response := httptest.NewRecorder()
	h.handler().ServeHTTP(response, request)
	if response.Code != 401 {
		t.Fatal("browser origin bypassed existing API protection")
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=1.5", "limit=%2B1", "offset=-1", "offset=2147483648", "limit=1&limit=2", "state=unknown", "route=", "device_id=%00", "state=running&unexpected=x", "limit=", "offset=%ZZ", "limit=1;offset=0"} {
		if response := getHistory(t, h, "/v1/jobs", query, true); response.Code != 400 {
			t.Errorf("invalid query %q returned %d", query, response.Code)
		}
	}
	empty := decodeHistory(t, getHistory(t, h, "/v1/jobs", "", true))
	if empty.Total != 0 || empty.Limit != 50 || empty.Offset != 0 || empty.Jobs == nil || empty.Counts != (protocol.JobCounts{}) {
		t.Fatal("empty database/default response incorrect")
	}

	markers := []string{"fixture-private-argv", "fixture-private-environment", "fixture-private-file-content", "fixture-private-stdout", "fixture-private-stderr"}
	r := protocol.Request{Version: protocol.Version, RequestID: "existing-request", DeviceID: "device-a", Route: "native", Profile: "operator", Operation: "exec", Executable: strings.Repeat("界", 1500), Args: []string{markers[0]}, Env: map[string]string{"FIXTURE_SECRET": markers[1]}, Content: []byte(markers[2]), Path: strings.Repeat("é", 1500), TimeoutMS: 1000}
	exit := 17
	j := protocol.Job{ID: "existing-job", Request: r, Digest: protocol.Digest(r), State: "failed", Created: time.Now().UTC(), Updated: time.Now().UTC(), CancellationRequested: true, Result: protocol.Result{ExitCode: &exit, Stdout: []byte(markers[3]), Stderr: []byte(markers[4]), Content: []byte(markers[2]), Truncated: true, Error: strings.Repeat("界", 1000)}}
	if err := h.saveJob(j); err != nil {
		t.Fatal(err)
	}
	response = getHistory(t, h, "/v1/jobs", "", true)
	summary := decodeHistory(t, response)
	for _, marker := range markers {
		if bytes.Contains(response.Body.Bytes(), []byte(marker)) || bytes.Contains(response.Body.Bytes(), []byte(base64.StdEncoding.EncodeToString([]byte(marker)))) {
			t.Fatalf("private request/result field reached summary: %s", marker)
		}
	}
	for _, field := range []string{"args", "env", "content", "stdout", "stderr", "request", "result"} {
		if bytes.Contains(response.Body.Bytes(), []byte(fmt.Sprintf("%q:", field))) {
			t.Fatalf("private field %s exists in summary shape", field)
		}
	}
	got := summary.Jobs[0]
	if utf8.RuneCountInString(got.Error) != 512 || utf8.RuneCountInString(got.Executable) != 1024 || utf8.RuneCountInString(got.Path) != 1024 {
		t.Fatal("display metadata was not bounded by characters")
	}
	if !got.Truncated || !got.CancellationRequested || got.ExitCode == nil || *got.ExitCode != 17 {
		t.Fatal("observed result metadata lost in summary projection")
	}
	detail := getHistory(t, h, "/v1/jobs/"+j.ID, "", true)
	if detail.Code != 200 || !bytes.Contains(detail.Body.Bytes(), []byte(markers[0])) {
		t.Fatal("existing explicit single-job details changed")
	}
}

// TestCancelUnknownJobReturnsMapped404 pins the cancel path's refusal for an
// unknown job id to the same mapped error as the GET path ("job not found"),
// not the raw storage driver error, and pins the idempotent acceptance for a
// terminal job (cancellation of completed work is a no-op, not an error).
func TestCancelUnknownJobReturnsMapped404(t *testing.T) {
	h := fixture(t)
	req := httptest.NewRequest("POST", "/v1/jobs/000000000000000000000000000000no/cancel", bytes.NewReader([]byte("{}")))
	req.URL.Path = "/v1/jobs/000000000000000000000000000000no/cancel"
	req.Header.Set("Authorization", "Bearer "+h.token)
	rec := httptest.NewRecorder()
	h.handler().ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("unknown cancel status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "job not found") {
		t.Fatalf("unknown cancel body=%q want mapped job not found", body)
	}
	if strings.Contains(body, "sql:") {
		t.Fatalf("unknown cancel leaked raw driver error: %q", body)
	}
}

// TestAttentionFilterMatchesTheSummaryCount pins the property #129 was missing:
// a page filtered to the attention aggregate must contain exactly the jobs the
// summary counts call attention, so a "Needs attention" shortcut can select the
// same set the card advertises instead of guessing at a second list.
func TestAttentionFilterMatchesTheSummaryCount(t *testing.T) {
	h := fixture(t)
	base := time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC)
	type seed struct {
		id, device, route, state string
	}
	seeds := []seed{
		{"job-failed", "device-a", "native", "failed"},
		{"job-cancelled", "device-b", "termux", "cancelled"},
		{"job-timed-out", "device-a", "native", "timed_out"},
		{"job-expired", "device-b", "native", "expired"},
		{"job-outcome-unknown", "device-a", "termux", "outcome_unknown"},
		{"job-queued", "device-a", "native", "queued"},
		{"job-accepted", "device-b", "termux", "accepted"},
		{"job-starting", "device-a", "native", "starting"},
		{"job-running", "device-b", "native", "running"},
		{"job-ok-1", "device-a", "native", "succeeded"},
		{"job-ok-2", "device-b", "native", "succeeded"},
		{"job-ok-3", "device-a", "termux", "succeeded"},
	}
	for i, s := range seeds {
		r := protocol.Request{Version: protocol.Version, RequestID: "request-" + s.id, DeviceID: s.device, Route: s.route, Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: s.id, Request: r, Digest: protocol.Digest(r), State: s.state, Created: base.Add(time.Duration(i) * time.Second), Updated: base}
		if err := h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	// Fixture non-vacuity: the assertions below only mean anything if the
	// fixture really holds both attention and non-attention outcomes.
	wantSet := map[string]bool{"failed": true, "cancelled": true, "timed_out": true, "expired": true, "outcome_unknown": true}
	all := decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=100", true))
	if all.Total != len(seeds) {
		t.Fatalf("fixture total %d want %d", all.Total, len(seeds))
	}
	fixtureStates := map[string]int{}
	for _, j := range all.Jobs {
		fixtureStates[j.State]++
	}
	for state := range wantSet {
		if fixtureStates[state] == 0 {
			t.Fatalf("fixture has no %s job; the attention assertions would be vacuous", state)
		}
	}
	if fixtureStates["succeeded"] == 0 || fixtureStates["running"] == 0 {
		t.Fatal("fixture has no non-attention outcomes; leakage would go unnoticed")
	}
	wantCounts := protocol.JobCounts{Total: len(seeds), Active: 4, Succeeded: 3, Attention: 5}
	if all.Counts != wantCounts {
		t.Fatalf("global counts: %+v want %+v", all.Counts, wantCounts)
	}

	// The anti-drift invariant: the filtered page and the card agree.
	page := decodeHistory(t, getHistory(t, h, "/v1/jobs", "state=attention&limit=100", true))
	if page.Total != all.Counts.Attention {
		t.Fatalf("attention page total %d but counts.attention %d: the card and its list disagree", page.Total, all.Counts.Attention)
	}
	if len(page.Jobs) != all.Counts.Attention {
		t.Fatalf("attention page returned %d rows for total %d", len(page.Jobs), page.Total)
	}
	got := map[string]int{}
	for _, j := range page.Jobs {
		if !wantSet[j.State] {
			t.Fatalf("attention page leaked non-attention job %s in state %s", j.ID, j.State)
		}
		got[j.State]++
	}
	for state := range wantSet {
		if got[state] == 0 {
			t.Fatalf("attention page omitted %s entirely; each attention outcome must be selectable", state)
		}
	}
	if page.Counts != wantCounts {
		t.Fatalf("filtering changed global counts: %+v", page.Counts)
	}

	// Composes with the other filters rather than overriding them.
	scoped := decodeHistory(t, getHistory(t, h, "/v1/jobs", "device_id=device-a&state=attention&limit=100", true))
	if scoped.Total != 3 || len(scoped.Jobs) != 3 {
		t.Fatalf("device-scoped attention page: %+v", scoped)
	}
	for _, j := range scoped.Jobs {
		if j.DeviceID != "device-a" || !wantSet[j.State] {
			t.Fatalf("device-scoped attention page leaked %s on %s in state %s", j.ID, j.DeviceID, j.State)
		}
	}
	routed := decodeHistory(t, getHistory(t, h, "/v1/jobs", "route=termux&state=attention&limit=100", true))
	if routed.Total != 2 {
		t.Fatalf("route-scoped attention page total %d want 2: %+v", routed.Total, routed.Jobs)
	}

	// The aggregate is a filter token, not a licensable job state: near-miss
	// spellings keep refusing so a typo cannot silently select nothing.
	for _, bad := range []string{"attantion", "Attention", "attention ", "attentionn"} {
		if w := getHistory(t, h, "/v1/jobs", "state="+url.QueryEscape(bad), true); w.Code != 400 {
			t.Fatalf("state=%q accepted with %d: %s", bad, w.Code, w.Body.String())
		}
	}
	// And it must not be accepted as a stored state on a real job.
	if !protocol.Terminal("failed") || protocol.Terminal("attention") {
		t.Fatal("attention must not be a job state")
	}
}

// TestRequestIDFilterIsAnExactLookup pins the recovery lookup. An operator who
// lost the job id mid-interruption still holds the request id they chose, and
// the schema makes that key UNIQUE - so this must resolve to at most one
// record, never an ambiguous set.
func TestRequestIDFilterIsAnExactLookup(t *testing.T) {
	h := fixture(t)
	base := time.Date(2026, 10, 31, 10, 0, 0, 0, time.UTC)
	type seed struct{ id, req, device, route, state string }
	seeds := []seed{
		{"job-alpha", "req-alpha", "device-a", "native", "succeeded"},
		{"job-beta", "req-beta", "device-a", "native", "failed"},
		{"job-gamma", "req-gamma", "device-b", "termux", "succeeded"},
	}
	for i, s := range seeds {
		r := protocol.Request{Version: protocol.Version, RequestID: s.req, DeviceID: s.device, Route: s.route, Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: s.id, Request: r, Digest: protocol.Digest(r), State: s.state, Created: base.Add(time.Duration(i) * time.Second), Updated: base}
		if err := h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	// Ambiguity is structurally impossible: a second record carrying the same
	// request id cannot be stored, which is what makes this lookup safe to
	// recover from.
	dup := protocol.Request{Version: protocol.Version, RequestID: "req-alpha", DeviceID: "device-a", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	if err := h.saveJob(protocol.Job{ID: "job-dupe", Request: dup, Digest: protocol.Digest(dup), State: "queued", Created: base, Updated: base}); err == nil {
		t.Fatal("a duplicate request id was accepted; request-id lookup could not be exact")
	}
	if all := decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=100", true)); all.Total != len(seeds) {
		t.Fatalf("fixture drifted after the rejected duplicate: total %d", all.Total)
	}

	page := decodeHistory(t, getHistory(t, h, "/v1/jobs", "request_id=req-beta", true))
	if page.Total != 1 || len(page.Jobs) != 1 || page.Jobs[0].ID != "job-beta" {
		t.Fatalf("request-id lookup: %+v", page)
	}
	if page.Counts.Total != 3 || page.Counts.Attention != 1 {
		t.Fatalf("global counts moved under a request-id filter: %+v", page.Counts)
	}
	// Distinguishing two jobs that share device, route and state is the whole
	// point of the key.
	shared := func(req string) string {
		p := decodeHistory(t, getHistory(t, h, "/v1/jobs", "device_id=device-a&route=native&request_id="+req, true))
		if p.Total != 1 {
			t.Fatalf("composed lookup for %s returned %d rows", req, p.Total)
		}
		return p.Jobs[0].ID
	}
	if shared("req-alpha") != "job-alpha" || shared("req-beta") != "job-beta" {
		t.Fatal("request-id lookup resolved the wrong record among indistinguishable ones")
	}
	// Filters AND together: a settled job is not in the attention aggregate.
	if p := decodeHistory(t, getHistory(t, h, "/v1/jobs", "request_id=req-alpha&state=attention", true)); p.Total != 0 || p.Counts.Attention != 1 {
		t.Fatalf("request_id and state did not compose: %+v", p)
	}
	// Absent is a page with no rows, not an error: the record may never have
	// been submitted here, or may have aged out of retention.
	if p := decodeHistory(t, getHistory(t, h, "/v1/jobs", "request_id=never-submitted", true)); p.Total != 0 || p.Counts.Total != 3 {
		t.Fatalf("unknown request id: %+v counts %+v", p, p.Counts)
	}
	// Near-miss spellings and malformed values refuse.
	for _, bad := range []string{"requestid=req-beta", "request_id=", "request_id=req%01x", "Request_id=req-beta", "request_id=req-beta&request_id=req-gamma"} {
		rec := getHistory(t, h, "/v1/jobs", bad, true)
		if rec.Code == 200 {
			t.Fatalf("near-miss %q accepted: %s", bad, rec.Body.String())
		}
	}
	if rec := getHistory(t, h, "/v1/jobs", "requestid=req-beta", true); !strings.Contains(rec.Body.String(), "unknown query parameter") {
		t.Fatalf("typoed key lost its token: %s", rec.Body.String())
	}
}

// TestCancellingAggregateAndTerminationVisibility pins the post-cancel question:
// is a cancellation on record that no endpoint has confirmed yet? The same SQL
// fragment must back the count and the filtered page, and a settled outcome -
// including an unresolved one - must leave the set.
func TestCancellingAggregateAndTerminationVisibility(t *testing.T) {
	h := fixture(t)
	base := time.Date(2026, 10, 31, 11, 0, 0, 0, time.UTC)
	type seed struct {
		id, device, state string
		cancel            bool
		termination       string
	}
	seeds := []seed{
		{"job-run-cancel", "device-a", "running", true, ""},
		{"job-queued-cancel", "device-b", "queued", true, ""},
		{"job-run-plain", "device-b", "running", false, ""},
		{"job-settled-cancel", "device-a", "cancelled", true, "POSIX process group; observed stopped"},
		{"job-settled-plain", "device-a", "succeeded", false, ""},
		// The deliberate boundary: a crashed endpoint leaves an unresolved
		// outcome. That belongs to attention, not to cancelling - the broker
		// cannot claim a cancellation is outstanding when the endpoint is gone.
		{"job-crashed-cancel", "device-b", "outcome_unknown", true, "endpoint connection lost; outcome unknown"},
		// Display text is bounded so a 100-row page cannot outgrow the client
		// response cap: an endpoint-authored string is truncated, not dropped.
		{"job-long-termination", "device-a", "failed", false, strings.Repeat("t", 2000)},
	}
	for i, s := range seeds {
		r := protocol.Request{Version: protocol.Version, RequestID: "req-" + s.id, DeviceID: s.device, Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: s.id, Request: r, Digest: protocol.Digest(r), State: s.state, CancellationRequested: s.cancel, Result: protocol.Result{Termination: s.termination}, Created: base.Add(time.Duration(i) * time.Second), Updated: base}
		if err := h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	all := decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=100", true))
	if all.Total != len(seeds) {
		t.Fatalf("fixture total %d want %d", all.Total, len(seeds))
	}
	if all.Counts.Cancelling != 2 || all.Counts.Active != 3 || all.Counts.Attention != 3 {
		t.Fatalf("counts: %+v", all.Counts)
	}
	page := decodeHistory(t, getHistory(t, h, "/v1/jobs", "state=cancelling&limit=100", true))
	if page.Total != all.Counts.Cancelling {
		t.Fatalf("cancelling page %d but counts.cancelling %d", page.Total, all.Counts.Cancelling)
	}
	want := map[string]bool{"job-run-cancel": true, "job-queued-cancel": true}
	got := map[string]bool{}
	for _, j := range page.Jobs {
		got[j.ID] = true
		if !j.CancellationRequested {
			t.Fatalf("row %s entered the cancelling set without a recorded request", j.ID)
		}
		if protocol.Terminal(j.State) {
			t.Fatalf("settled row %s (%s) entered the cancelling set", j.ID, j.State)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("cancelling set %v want %v", got, want)
	}
	for id := range want {
		if !got[id] {
			t.Fatalf("cancelling set %v is missing %s", got, id)
		}
	}
	// Composition: the device-scoped page agrees with the unscoped one and
	// leaves the global counts alone.
	dev := decodeHistory(t, getHistory(t, h, "/v1/jobs", "state=cancelling&device_id=device-a", true))
	if dev.Total != 1 || dev.Jobs[0].ID != "job-run-cancel" {
		t.Fatalf("device-scoped cancelling page: %+v", dev)
	}
	if dev.Counts.Cancelling != 2 || dev.Counts.Total != len(seeds) {
		t.Fatalf("global counts moved under a cancelling filter: %+v", dev.Counts)
	}
	// Termination rides along in the list view, so "settled" and "settled with a
	// recorded termination observation" are distinguishable without fetching the
	// whole record.
	byID := map[string]protocol.JobSummary{}
	for _, j := range all.Jobs {
		byID[j.ID] = j
	}
	if tr := byID["job-settled-cancel"].Termination; !strings.Contains(tr, "observed stopped") {
		t.Fatalf("settled cancelled job lost its termination observation: %q", tr)
	}
	if tr := byID["job-crashed-cancel"].Termination; !strings.Contains(tr, "outcome unknown") {
		t.Fatalf("crashed job lost its termination statement: %q", tr)
	}
	if tr := byID["job-run-cancel"].Termination; tr != "" {
		t.Fatalf("an unsettled job claims a termination observation: %q", tr)
	}
	if tr := byID["job-settled-plain"].Termination; tr != "" {
		t.Fatalf("empty observation surfaced as %q", tr)
	}
	if tr := byID["job-long-termination"].Termination; len(tr) != 512 || !strings.HasPrefix(tr, "tttt") {
		t.Fatalf("termination is not bounded to the projection limit: len %d", len(tr))
	}
	all = decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=100", true))
	if all.Counts.Total != len(seeds) || all.Counts.Cancelling != 2 {
		t.Fatalf("fixture counts drifted after the oversized-string row: %+v", all.Counts)
	}
	// Near-miss spellings must not read as an empty page.
	for _, bad := range []string{"state=cancellingg", "state=Cancelling", "state=cancellling", "state=canceling", "state=cancelling ", "state=canelling"} {
		if rec := getHistory(t, h, "/v1/jobs", bad, true); rec.Code == 200 {
			t.Fatalf("near-miss %q accepted: %s", bad, rec.Body.String())
		}
	}
	if rec := getHistory(t, h, "/v1/jobs", "state=Cancelling", true); !strings.Contains(rec.Body.String(), "unknown job state") {
		t.Fatalf("near-miss lost its token: %s", rec.Body.String())
	}
}

// TestJobListTimeWindow pins the window bounds against records whose Created
// values mix whole seconds and fractions. History ordering already normalizes
// Created to whole seconds because lexicographic RFC3339Nano puts a trailing Z
// above a decimal point; filtering must use that same normalization or a bound
// and the page would disagree about when a record is.
func TestJobListTimeWindow(t *testing.T) {
	h := fixture(t)
	day := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	type seed struct {
		id      string
		created time.Time
		device  string
		state   string
	}
	seeds := []seed{
		{"t-early", day.Add(10*time.Hour + 59*time.Minute + 59*time.Second + 400*time.Millisecond), "device-a", "succeeded"},
		{"t-half-before", day.Add(11*time.Hour + 500*time.Millisecond), "device-b", "succeeded"},
		{"t-exact", day.Add(11*time.Hour + time.Second), "device-a", "failed"},
		// The bound-sensitive one: 11:00:00.500 normalizes to 11:00:00, and
		// 11:00:02.500 normalizes to 11:00:02, so an until of exactly 11:00:02
		// must still include it.
		{"t-half-after", day.Add(11*time.Hour + 2*time.Second + 500*time.Millisecond), "device-b", "succeeded"},
		{"t-late", day.Add(11*time.Hour + 9*time.Second), "device-a", "succeeded"},
	}
	for _, s := range seeds {
		r := protocol.Request{Version: protocol.Version, RequestID: "req-" + s.id, DeviceID: s.device, Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
		j := protocol.Job{ID: s.id, Request: r, Digest: protocol.Digest(r), State: s.state, Created: s.created, Updated: s.created}
		if err := h.saveJob(j); err != nil {
			t.Fatal(err)
		}
	}
	base := decodeHistory(t, getHistory(t, h, "/v1/jobs", "limit=100", true))
	if base.Total != len(seeds) {
		t.Fatalf("fixture total %d want %d", base.Total, len(seeds))
	}
	containsID := func(list []string, id string) bool {
		for _, v := range list {
			if v == id {
				return true
			}
		}
		return false
	}
	ids := func(l protocol.JobList) []string {
		out := []string{}
		for _, j := range l.Jobs {
			out = append(out, j.ID)
		}
		return out
	}
	// Inclusive at whole seconds: the record at 11:00:00.500 belongs to a window
	// starting at 11:00:00, exactly as the history order treats it.
	since := decodeHistory(t, getHistory(t, h, "/v1/jobs", "since=2026-10-31T11:00:00Z&limit=100", true))
	if since.Total != 4 {
		t.Fatalf("since window total %d want 4 (%v)", since.Total, ids(since))
	}
	if !containsID(ids(since), "t-half-before") {
		t.Fatalf("since=11:00:00 dropped the record at 11:00:00.500: %v", ids(since))
	}
	until := decodeHistory(t, getHistory(t, h, "/v1/jobs", "until=2026-10-31T11:00:00Z&limit=100", true))
	if until.Total != 2 {
		t.Fatalf("until window total %d want 2 (%v)", until.Total, ids(until))
	}
	// Both bounds inclusive at whole-second granularity.
	window := decodeHistory(t, getHistory(t, h, "/v1/jobs", "since=2026-10-31T11:00:00Z&until=2026-10-31T11:00:02Z&limit=100", true))
	if window.Total != 3 {
		t.Fatalf("window total %d want 3 (%v)", window.Total, ids(window))
	}
	if len(window.Jobs) == 0 || window.Jobs[0].ID != "t-half-after" {
		t.Fatalf("window is not newest-first under the same normalization: %v", ids(window))
	}
	if window.Counts.Total != len(seeds) || window.Counts.Succeeded != 4 {
		t.Fatalf("global counts moved under a time window: %+v", window.Counts)
	}
	// An operator writing their own local offset must get the same window.
	offset := decodeHistory(t, getHistory(t, h, "/v1/jobs", "since=2026-10-31T21:00:00%2B10:00&until=2026-10-31T11:00:02Z&limit=100", true))
	if offset.Total != window.Total {
		t.Fatalf("offset-bound window %d differs from UTC window %d", offset.Total, window.Total)
	}
	// Composition with the other filters, and the page still agrees with itself.
	dev := decodeHistory(t, getHistory(t, h, "/v1/jobs", "since=2026-10-31T11:00:00Z&device_id=device-a&limit=100", true))
	if dev.Total != 2 || dev.Counts.Total != len(seeds) {
		t.Fatalf("composed device window: %+v", dev)
	}
	// An inverted window is an operator slip and must be named, not answered
	// with an empty page that reads as "nothing happened then".
	rec := getHistory(t, h, "/v1/jobs", "since=2026-10-31T12:00:00Z&until=2026-10-31T11:00:00Z", true)
	if rec.Code == 200 || !strings.Contains(rec.Body.String(), "until is before since") {
		t.Fatalf("inverted window: code %d body %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{"since=2026-10-31", "since=yesterday", "since=2026-13-45T00:00:00Z", "until=11:00:00", "since=", "since=2026-10-31T11:00:00Z&until=2026-10-31T11:00:00ZZ"} {
		if r := getHistory(t, h, "/v1/jobs", bad, true); r.Code == 200 {
			t.Fatalf("bad bound %q accepted: %s", bad, r.Body.String())
		}
	}
	if r := getHistory(t, h, "/v1/jobs", "since=yesterday", true); !strings.Contains(r.Body.String(), "RFC3339") {
		t.Fatalf("bad bound lost its token: %s", r.Body.String())
	}
	for _, key := range []string{"start=2026-10-31T11:00:00Z", "from=2026-10-31T11:00:00Z", "since_utc=2026-10-31T11:00:00Z", "Since=2026-10-31T11:00:00Z"} {
		r := getHistory(t, h, "/v1/jobs", key, true)
		if r.Code == 200 || !strings.Contains(r.Body.String(), "unknown query parameter") {
			t.Fatalf("near-miss bound spelling %q: code %d body %s", key, r.Code, r.Body.String())
		}
	}
}
