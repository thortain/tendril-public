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

func TestTransferHistoryPagesBeyondOldLimit(t *testing.T) {
	h := fixture(t)
	tx, err := h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare("INSERT INTO transfers(k,request_id,digest,data,offset) VALUES(?,?,?,?,0)")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Add(-2 * time.Hour)
	for i := 0; i < 1501; i++ {
		id := fmt.Sprintf("bulk-%05d", i)
		tr := protocol.Transfer{ID: id, RequestID: id, DeviceID: "fixture", Route: "native", Direction: "upload", State: "succeeded", Created: base.Add(time.Duration(i) * time.Second), Expires: base.Add(24 * time.Hour)}
		b, err := json.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = stmt.Exec(id, id, "digest", b); err != nil {
			t.Fatal(err)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, page := apiDecodeList(t, h, "?limit=2&offset=1000")
	if page.Total != 1501 || page.Counts.Total != 1501 || page.Counts.Succeeded != 1501 || len(page.Transfers) != 2 || page.Transfers[0].ID != "bulk-00500" || page.Transfers[1].ID != "bulk-00499" {
		t.Fatalf("history missing or wrong order: %+v", page)
	}
}

func TestOpeningTransfersAppearAsActiveUntilExpired(t *testing.T) {
	h := fixture(t)
	now := time.Now().UTC()
	for _, x := range []struct {
		id      string
		expires time.Time
	}{{"opening-live", now.Add(time.Hour)}, {"opening-expired", now.Add(-time.Hour)}} {
		tr := protocol.Transfer{ID: x.id, RequestID: x.id, Digest: x.id, State: "opening", Created: now, Expires: x.expires}
		if err := h.saveTransfer(tr); err != nil {
			t.Fatal(err)
		}
	}
	_, all := apiDecodeList(t, h, "")
	if all.Counts.Active != 1 || all.Counts.Attention != 1 {
		t.Fatalf("opening counts: %+v", all.Counts)
	}
	_, active := apiDecodeList(t, h, "?state=active")
	if active.Total != 1 || active.Transfers[0].ID != "opening-live" {
		t.Fatalf("active: %+v", active)
	}
	_, expired := apiDecodeList(t, h, "?state=expired")
	if expired.Total != 1 || expired.Transfers[0].ID != "opening-expired" {
		t.Fatalf("expired: %+v", expired)
	}
}

// TestTransferListFiltersAndGlobalCounts pins the transfer list against the
// same discipline as job history: filters narrow the page, counts never do,
// aggregates resolve to the same sets the summary advertises, and near-miss
// tokens refuse rather than widening the result.
func TestTransferListFiltersAndGlobalCounts(t *testing.T) {
	h := fixture(t)
	base := protocol.Transfer{Profile: "operator", WriteMode: "create", Size: 10, Digest: "d"}
	now := time.Now().UTC()
	// One row per state, across two devices and both directions, with distinct
	// creation times so newest-first ordering is checkable.
	seed := []struct {
		id, device, route, direction, state string
		age                                 time.Duration
	}{
		{"tr-staged-a", "dev-one", "native", "upload", "staged", 1 * time.Hour},
		{"tr-staged-b", "dev-two", "lab", "download", "staged", 2 * time.Hour},
		{"tr-succeeded", "dev-one", "native", "upload", "succeeded", 3 * time.Hour},
		{"tr-failed", "dev-two", "lab", "upload", "failed", 4 * time.Hour},
		{"tr-aborted", "dev-one", "native", "download", "aborted", 5 * time.Hour},
		{"tr-expired", "dev-two", "lab", "download", "expired", 6 * time.Hour},
		{"tr-staged-c", "dev-one", "lab", "download", "staged", 7 * time.Hour},
	}
	for i, s := range seed {
		tr := base
		tr.ID, tr.DeviceID, tr.Route, tr.Direction, tr.State = s.id, s.device, s.route, s.direction, s.state
		tr.RequestID = "req-" + s.id
		tr.Created, tr.Updated = now.Add(-s.age), now.Add(-s.age+time.Minute)
		if i == 0 && tr.Created.IsZero() {
			t.Fatal("fixture clock collapsed")
		}
		if e := h.saveTransfer(tr); e != nil {
			t.Fatal(e)
		}
	}

	get := func(query string) (*httptest.ResponseRecorder, protocol.TransferList) {
		t.Helper()
		rec := apiGet(t, h, "/v1/transfers"+query, true)
		var v protocol.TransferList
		if rec.Code == 200 {
			if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
				t.Fatalf("decode %q: %v", rec.Body.String(), e)
			}
		}
		return rec, v
	}

	rec, all := get("")
	if rec.Code != 200 {
		t.Fatalf("unfiltered list: %d %s", rec.Code, rec.Body.String())
	}
	if all.Total != 7 || len(all.Transfers) != 7 {
		t.Fatalf("unfiltered total: %+v", all)
	}
	if all.Counts.Total != 7 || all.Counts.Active != 3 || all.Counts.Succeeded != 1 || all.Counts.Attention != 3 {
		t.Fatalf("global counts: %+v", all.Counts)
	}
	if all.Counts.Active+all.Counts.Succeeded+all.Counts.Attention != all.Counts.Total {
		t.Fatalf("counts do not account for every state: %+v", all.Counts)
	}
	// Non-vacuity: every state and both directions are actually represented.
	seen := map[string]bool{}
	dirs := map[string]bool{}
	for _, tr := range all.Transfers {
		seen[tr.State] = true
		dirs[tr.Direction] = true
	}
	for _, st := range []string{"staged", "succeeded", "failed", "aborted", "expired"} {
		if !seen[st] {
			t.Fatalf("fixture lost state %s; aggregate assertions would be vacuous", st)
		}
	}
	if !dirs["upload"] || !dirs["download"] {
		t.Fatalf("fixture lost a direction: %+v", dirs)
	}
	if all.Transfers[0].ID != "tr-staged-a" || all.Transfers[6].ID != "tr-staged-c" {
		t.Fatalf("newest-first order changed: %s .. %s", all.Transfers[0].ID, all.Transfers[6].ID)
	}

	rec, att := get("?state=attention")
	if rec.Code != 200 {
		t.Fatalf("attention page: %d %s", rec.Code, rec.Body.String())
	}
	if att.Total != all.Counts.Attention {
		t.Fatalf("attention page total %d but counts.attention %d", att.Total, all.Counts.Attention)
	}
	got := map[string]bool{}
	for _, tr := range att.Transfers {
		switch tr.State {
		case "failed", "aborted", "expired":
			got[tr.State] = true
		default:
			t.Fatalf("attention page leaked state %s", tr.State)
		}
	}
	if len(got) != 3 {
		t.Fatalf("attention aggregate missing outcomes: %+v", got)
	}

	if _, act := get("?state=active"); act.Total != all.Counts.Active || act.Total != 3 {
		t.Fatalf("active aggregate: %+v vs %+v", act, all.Counts)
	}

	// Composition: narrowing the page must not narrow the counts.
	rec, both := get("?device_id=dev-two&state=attention")
	if rec.Code != 200 || both.Total != 2 {
		t.Fatalf("composed filter dev-two+attention: %d %+v", rec.Code, both)
	}
	if _, one := get("?device_id=dev-one&state=attention"); one.Total != 1 {
		t.Fatalf("composed filter dev-one+attention: %+v", one)
	}
	if both.Counts.Total != 7 || both.Counts.Attention != 3 {
		t.Fatalf("filtering rewrote the global counts: %+v", both.Counts)
	}
	if both.Offset != 0 || both.Limit != 50 {
		t.Fatalf("defaults not echoed: %+v", both)
	}

	// Four of the seven seeded rows are downloads; the count is written out
	// rather than derived so a fixture edit cannot silently renumber the
	// aggregate assertions below it.
	if _, dir := get("?direction=download"); dir.Total != 4 || dir.Counts.Total != 7 {
		t.Fatalf("direction filter: total %d counts %+v", dir.Total, dir.Counts)
	}
	if _, up := get("?direction=upload"); up.Total != 3 {
		t.Fatalf("upload filter: total %d", up.Total)
	}

	// Paging over the filtered set: totals stay the filtered total and the two
	// pages are disjoint.
	_, p0 := get("?state=attention&limit=1&offset=0")
	_, p1 := get("?state=attention&limit=1&offset=1")
	if len(p0.Transfers) != 1 || len(p1.Transfers) != 1 {
		t.Fatalf("page sizes: %d/%d", len(p0.Transfers), len(p1.Transfers))
	}
	if p0.Total != 3 || p1.Total != 3 {
		t.Fatalf("paging changed the filtered total: %d/%d", p0.Total, p1.Total)
	}
	if p0.Transfers[0].ID == p1.Transfers[0].ID {
		t.Fatalf("pages overlap: both start at %s", p0.Transfers[0].ID)
	}
	if _, past := get("?state=attention&limit=10&offset=99"); past.Total != 3 || len(past.Transfers) != 0 {
		t.Fatalf("offset past the end must be an empty page with the total intact: %+v", past)
	}

	// Near-miss tokens refuse; they must not read as "no filter".
	// The documented bound is inclusive at the top: 500 rows are a valid
	// request, 501 are not.
	if rec, big := get("?limit=500"); rec.Code != 200 || big.Limit != 500 || big.Total != 7 {
		t.Fatalf("limit=500 must be accepted: %d %+v", rec.Code, big)
	}

	for _, bad := range []string{
		"?state=attantion", "?state=Attention", "?state=attention+", "?state=attentionn",
		"?direction=uplad", "?direction=UPLOAD", "?limit=0", "?limit=501", "?limit=abc",
		"?device=dev-one", "?states=attention", "?",
	} {
		rec, _ = get(bad)
		if strings.HasSuffix(bad, "?") {
			if rec.Code != 200 {
				t.Fatalf("bare %q must be accepted: %d %s", bad, rec.Code, rec.Body.String())
			}
			continue
		}
		if rec.Code != 400 {
			t.Fatalf("near-miss %q was not refused: %d %s", bad, rec.Code, rec.Body.String())
		}
	}
	for _, want := range []string{"unknown transfer state", "unknown transfer direction", "unknown query parameter", "limit must be between 1 and 500", "must be an integer", "invalid device_id"} {
		var bodies []string
		for _, bad := range []string{"?state=attantion", "?direction=uplad", "?device=dev-one", "?limit=0", "?limit=abc", "?limit=", "?offset=abc", "?device_id=dev%00one"} {
			rec, _ = get(bad)
			if rec.Code != 400 {
				t.Fatalf("near-miss %q was not refused: %d %s", bad, rec.Code, rec.Body.String())
			}
			bodies = append(bodies, bad+" -> "+rec.Body.String())
		}
		joined := strings.Join(bodies, "\n")
		if !strings.Contains(joined, want) {
			t.Fatalf("no refusal carried the token %q:\n%s", want, joined)
		}
	}
	// A refused query must not have changed anything.
	if _, after := get(""); after.Total != 7 || after.Counts.Attention != 3 {
		t.Fatalf("refused queries changed retained transfers: %+v", after.Counts)
	}
}

// TestExpiredTransferStopsReadingAsActive pins the reading that makes the
// transfer aggregates worth having: a staged record past its 24h expiry is
// refused with TRANSFER_EXPIRED on the next chunk or final, so the list must
// not keep advertising it as in-flight work. The stored record stays as
// written - the broker's lazy-delete paths still own that lifecycle - and both
// the page and the single-record view must agree.
func TestExpiredTransferStopsReadingAsActive(t *testing.T) {
	h := fixture(t)
	now := time.Now().UTC()
	tr := protocol.Transfer{ID: "tr-late", RequestID: "req-late", DeviceID: "dev-one", Route: "native", Profile: "operator", Direction: "upload", Path: "/tmp/late", WriteMode: "create", Size: 5, Digest: "d", State: "staged", Offset: 5, Created: now.Add(-30 * time.Hour), Updated: now.Add(-25 * time.Hour), Expires: now.Add(-time.Hour)}
	if e := h.saveTransfer(tr); e != nil {
		t.Fatal(e)
	}
	live := tr
	live.ID, live.RequestID, live.Expires = "tr-live", "req-live", now.Add(23*time.Hour)
	if e := h.saveTransfer(live); e != nil {
		t.Fatal(e)
	}

	rec, v := apiDecodeList(t, h, "")
	if rec.Code != 200 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	states := map[string]string{}
	for _, x := range v.Transfers {
		states[x.ID] = x.State
	}
	if states["tr-late"] != "expired" {
		t.Fatalf("an expired staged transfer still reads as %q", states["tr-late"])
	}
	if states["tr-live"] != "staged" {
		t.Fatalf("a live staged transfer must still read as %q", states["tr-live"])
	}
	if v.Counts.Active != 1 || v.Counts.Attention != 1 {
		t.Fatalf("counts after expiry derivation: %+v", v.Counts)
	}
	if _, act := apiDecodeList(t, h, "?state=active"); act.Total != 1 {
		t.Fatalf("active aggregate still counts dead work: %+v", act)
	}
	if _, st := apiDecodeList(t, h, "?state=staged"); st.Total != 1 {
		t.Fatalf("staged filter still counts dead work: %+v", st)
	}
	rec, ex := apiDecodeList(t, h, "?state=expired")
	if rec.Code != 200 || ex.Total != 1 || ex.Transfers[0].ID != "tr-late" {
		t.Fatalf("expired filter: %d %+v", rec.Code, ex)
	}
	if one := apiGet(t, h, "/v1/transfers/tr-late", true); one.Code != 200 || !strings.Contains(one.Body.String(), `"state":"expired"`) {
		t.Fatalf("single record disagrees with the page: %d %s", one.Code, one.Body.String())
	}
	// Read-time only: the durable record is untouched, so the broker's own
	// expiry path (delete + TRANSFER_EXPIRED) still governs resumption.
	saved, _, e := h.loadTransfer("tr-late")
	if e != nil {
		t.Fatal(e)
	}
	if saved.State != "staged" {
		t.Fatalf("the listing rewrote the stored record: %q", saved.State)
	}
}

func apiDecodeList(t *testing.T, h *Host, query string) (*httptest.ResponseRecorder, protocol.TransferList) {
	t.Helper()
	rec := apiGet(t, h, "/v1/transfers"+query, true)
	var v protocol.TransferList
	if rec.Code == 200 {
		if e := json.Unmarshal(rec.Body.Bytes(), &v); e != nil {
			t.Fatalf("decode %q: %v", rec.Body.String(), e)
		}
	}
	return rec, v
}
