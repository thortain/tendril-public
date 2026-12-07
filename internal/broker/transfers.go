package broker

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Chunked broker-mediated uploads. The broker keeps durable transfer records
// (dedup, resume offsets, expiry) and relays open/chunk/final/abort steps to
// the endpoint over the existing device stream, waiting synchronously for the
// endpoint ack. The global registry lock is released during the wait, so a
// per-transfer gate and an ack router on a dedicated small mutex keep the
// stream path independent of client API serialization.

type transferGate struct {
	busy bool
}

var (
	tmu      sync.Mutex
	tgates   = map[string]*transferGate{}
	tpending = map[string]chan protocol.Message{}
)

func gateFor(id string) *transferGate {
	tmu.Lock()
	defer tmu.Unlock()
	g := tgates[id]
	if g == nil {
		g = &transferGate{}
		tgates[id] = g
	}
	return g
}

// routeTransferAck delivers an endpoint ack (including read payload bytes) to
// the waiting handler.
func routeTransferAck(m protocol.Message) {
	if m.Transfer == nil {
		return
	}
	tmu.Lock()
	defer tmu.Unlock()
	if ch, ok := tpending[m.Transfer.ID]; ok {
		select {
		case ch <- m:
		default:
		}
	}
}

func transferRoundTrip(c *connection, kind string, t protocol.Transfer, data []byte, wait time.Duration) (protocol.Transfer, []byte, error) {
	ch := make(chan protocol.Message, 1)
	tmu.Lock()
	tpending[t.ID] = ch
	tmu.Unlock()
	defer func() {
		tmu.Lock()
		delete(tpending, t.ID)
		tmu.Unlock()
	}()
	select {
	case c.out <- protocol.Message{Kind: kind, Transfer: &t, Data: data}:
	default:
		return t, nil, errors.New("BACKPRESSURE: endpoint stream busy")
	}
	select {
	case got := <-ch:
		if got.Transfer == nil || got.Transfer.Digest != t.Digest {
			return t, nil, errors.New("TRANSFER_STATE_CONFLICT: ack digest mismatch")
		}
		return *got.Transfer, got.Data, nil
	case <-time.After(wait):
		return t, nil, fmt.Errorf("TRANSFER_ACK_TIMEOUT: %s", kind)
	}
}

func (h *Host) loadTransfer(id string) (protocol.Transfer, int64, error) {
	var b []byte
	var saved int64
	e := h.db.QueryRow("SELECT data, offset FROM transfers WHERE k=?", id).Scan(&b, &saved)
	if e != nil {
		return protocol.Transfer{}, 0, e
	}
	var t protocol.Transfer
	e = json.Unmarshal(b, &t)
	return t, saved, e
}

func (h *Host) saveTransfer(t protocol.Transfer) error {
	b, e := json.Marshal(t)
	if e != nil {
		return e
	}
	_, e = h.db.Exec("INSERT INTO transfers(k,request_id,digest,data,offset) VALUES(?,?,?,?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data, offset=excluded.offset", t.ID, t.RequestID, t.Digest, b, t.Offset)
	return e
}

func (h *Host) loadTransferByRequest(rid string) (protocol.Transfer, error) {
	var b []byte
	e := h.db.QueryRow("SELECT data FROM transfers WHERE request_id=?", rid).Scan(&b)
	if e != nil {
		return protocol.Transfer{}, e
	}
	var t protocol.Transfer
	e = json.Unmarshal(b, &t)
	return t, e
}

type transferOpenBody struct {
	RequestID      string `json:"request_id"`
	DeviceID       string `json:"device_id"`
	Route          string `json:"route"`
	Profile        string `json:"profile"`
	Direction      string `json:"direction"`
	Path           string `json:"path"`
	WriteMode      string `json:"write_mode"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
	SourceSHA256   string `json:"source_sha256,omitempty"`
	Size           int64  `json:"size"`
}

func (h *Host) createTransfer(w http.ResponseWriter, r *http.Request) {
	var body transferOpenBody
	if e := decode(r, &body); e != nil {
		fail(w, 400, e)
		return
	}
	now := time.Now().UTC()
	t := protocol.Transfer{RequestID: body.RequestID, DeviceID: body.DeviceID, Route: body.Route, Profile: body.Profile, Direction: body.Direction, Path: body.Path, WriteMode: body.WriteMode, ExpectedSHA256: body.ExpectedSHA256, SourceSHA256: body.SourceSHA256, Size: body.Size, State: "opening", Created: now, Updated: now, Expires: now.Add(24 * time.Hour)}
	if e := t.Validate(); e != nil {
		fail(w, 400, e)
		return
	}
	if existing, e := h.loadTransferByRequest(t.RequestID); e == nil {
		if existing.Digest == transferDigest(t) {
			if o, ok := h.transferOffsets[existing.ID]; ok && o > existing.Offset {
				existing.Offset = o
			}
			if existing.State != "opening" {
				jsonReply(w, 200, existing) // resume or replay the retained completion
				return
			}
			t = existing // Retry an unacknowledged open using its original identity.
		} else {
			fail(w, 409, errors.New("IDEMPOTENCE_CONFLICT: request_id is bound to a different transfer"))
			return
		}
	} else if e != sql.ErrNoRows {
		fail(w, 500, e)
		return
	}
	d, e := h.loadDevice(t.DeviceID, t.Route)
	if e != nil {
		fail(w, 404, e)
		return
	}
	if d.Revoked || d.Profile != t.Profile || !protocol.CapabilityAllowed(d.Capabilities, "transfer") {
		fail(w, 403, errors.New("PERMISSION_DENIED: device grant does not allow transfer"))
		return
	}
	c := h.conns[deviceKey(d.ID, d.Route)]
	if !c.online(time.Now().UTC()) {
		fail(w, 409, errors.New("DEVICE_OFFLINE"))
		return
	}
	if t.ID == "" {
		var live int
		if e = h.db.QueryRow(`SELECT count(*) FROM transfers WHERE json_extract(data,'$.state') NOT IN ('succeeded','aborted','expired')`).Scan(&live); e != nil {
			fail(w, 500, e)
			return
		}
		if live >= 20 {
			fail(w, 429, errors.New("RESOURCE_LIMIT: 20 concurrent transfers"))
			return
		}
		t.ID = ID()
		t.Digest = transferDigest(t)
		// Reserve capacity and the resume identity before releasing the lock.
		// A timeout cannot establish whether the endpoint staged this open.
		if e = h.saveTransfer(t); e != nil {
			fail(w, 500, e)
			return
		}
	}
	gate := gateFor(t.ID)
	tmu.Lock()
	if gate.busy {
		tmu.Unlock()
		fail(w, 409, errors.New("TRANSFER_BUSY"))
		return
	}
	gate.busy = true
	tmu.Unlock()
	h.mu.Unlock()
	ack, _, e := transferRoundTrip(c, "transfer-open", t, nil, 15*time.Second)
	h.mu.Lock()
	tmu.Lock()
	gate.busy = false
	delete(tgates, t.ID)
	tmu.Unlock()
	if e == nil && ack.Error != "" {
		e = errors.New(ack.Error)
	}
	if e != nil {
		fail(w, 409, e)
		return
	}
	ack.RequestID = t.RequestID
	if err := h.saveTransfer(ack); err != nil {
		fail(w, 500, err)
		return
	}
	jsonReply(w, 202, ack)
}

// transferDigest is stable for the same open request; runtime fields are
// excluded so re-opening after a restart binds to the same staged state.
func transferDigest(t protocol.Transfer) string {
	t.ID, t.Offset, t.State, t.Error = "", 0, "", ""
	t.Created, t.Updated, t.Expires = time.Time{}, time.Time{}, time.Time{}
	return protocol.Digest(t)
}

type transferChunkBody struct {
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

func transferID(path, suffix string) string {
	return strings.TrimSuffix(strings.TrimPrefix(path, "/v1/transfers/"), suffix)
}

func (h *Host) chunkTransfer(w http.ResponseWriter, r *http.Request) {
	id := transferID(r.URL.Path, "/chunk")
	t, saved, e := h.loadTransfer(id)
	if e != nil {
		fail(w, 404, errors.New("transfer not found"))
		return
	}
	if t.State != "staged" {
		fail(w, 409, fmt.Errorf("TRANSFER_STATE: transfer is %s", t.State))
		return
	}
	if t.Direction == "download" {
		fail(w, 409, errors.New("TRANSFER_STATE: downloads pull bytes with GET /v1/transfers/<id>/data"))
		return
	}
	if time.Now().UTC().After(t.Expires) {
		h.db.Exec("DELETE FROM transfers WHERE k=?", id)
		fail(w, 410, errors.New("TRANSFER_EXPIRED"))
		return
	}
	var body transferChunkBody
	if e = decode(r, &body); e != nil {
		fail(w, 400, e)
		return
	}
	if len(body.Data) == 0 || len(body.Data) > protocol.MaxChunkSize {
		fail(w, 400, errors.New("TRANSFER_CHUNK_RANGE: 1..64 KiB"))
		return
	}
	if o, ok := h.transferOffsets[id]; ok && o > t.Offset {
		t.Offset = o
	}
	if body.Offset != t.Offset {
		fail(w, 409, fmt.Errorf("TRANSFER_DESYNC: broker staged offset is %d", t.Offset))
		return
	}
	c := h.conns[deviceKey(t.DeviceID, t.Route)]
	if !c.online(time.Now().UTC()) {
		fail(w, 409, errors.New("DEVICE_OFFLINE: re-open the transfer after the device reconnects"))
		return
	}
	gate := gateFor(id)
	tmu.Lock()
	if gate.busy {
		tmu.Unlock()
		fail(w, 409, errors.New("TRANSFER_BUSY"))
		return
	}
	gate.busy = true
	tmu.Unlock()
	h.mu.Unlock()
	ack, _, e := transferRoundTrip(c, "transfer-chunk", t, body.Data, 15*time.Second)
	h.mu.Lock()
	tmu.Lock()
	gate.busy = false
	delete(tgates, id)
	tmu.Unlock()
	if e == nil && ack.Error != "" {
		e = errors.New(ack.Error)
	}
	if e != nil {
		// A staged-but-not-acked chunk may be replayed: offset semantics on
		// the endpoint are authoritative and idempotent.
		fail(w, 409, e)
		return
	}
	t.Offset = ack.Offset
	h.transferOffsets[id] = ack.Offset
	t.Updated = time.Now().UTC()
	if t.Offset >= t.Size || t.Offset-saved >= 4<<20 {
		if e = h.saveTransfer(t); e != nil {
			fail(w, 500, e)
			return
		}
	}
	jsonReply(w, 200, t)
}

func (h *Host) stepTransfer(w http.ResponseWriter, r *http.Request, suffix, kind string, wait time.Duration) {
	id := transferID(r.URL.Path, suffix)
	t, _, e := h.loadTransfer(id)
	if e != nil {
		fail(w, 404, errors.New("transfer not found"))
		return
	}
	if o, ok := h.transferOffsets[id]; ok && o > t.Offset {
		t.Offset = o
	}
	if kind == "transfer-final" && t.State != "staged" && t.State != "failed" {
		if t.State == "succeeded" {
			jsonReply(w, 200, t)
			return
		}
		fail(w, 409, fmt.Errorf("TRANSFER_STATE: transfer is %s", t.State))
		return
	}
	c := h.conns[deviceKey(t.DeviceID, t.Route)]
	if !c.online(time.Now().UTC()) {
		fail(w, 409, errors.New("DEVICE_OFFLINE"))
		return
	}
	gate := gateFor(id)
	tmu.Lock()
	if gate.busy {
		tmu.Unlock()
		fail(w, 409, errors.New("TRANSFER_BUSY"))
		return
	}
	gate.busy = true
	tmu.Unlock()
	h.mu.Unlock()
	ack, _, e := transferRoundTrip(c, kind, t, nil, wait)
	h.mu.Lock()
	tmu.Lock()
	gate.busy = false
	delete(tgates, id)
	tmu.Unlock()
	if kind == "transfer-abort" {
		h.db.Exec("DELETE FROM transfers WHERE k=?", id)
		delete(h.transferOffsets, id)
		jsonReply(w, 200, protocol.Transfer{ID: id, State: "aborted"})
		return
	}
	if e == nil && ack.Error != "" {
		e = errors.New(ack.Error)
	}
	if e != nil {
		fail(w, 409, e)
		return
	}
	ack.RequestID = t.RequestID
	if e = h.saveTransfer(ack); e != nil {
		fail(w, 500, e)
		return
	}
	delete(h.transferOffsets, id)
	jsonReply(w, 200, ack)
}

func (h *Host) getTransfer(w http.ResponseWriter, r *http.Request) {
	t, _, e := h.loadTransfer(transferID(r.URL.Path, ""))
	if e != nil {
		fail(w, 404, errors.New("transfer not found"))
		return
	}
	if o, ok := h.transferOffsets[t.ID]; ok && o > t.Offset {
		t.Offset = o
	}
	// Same reading as the list: one record and the page must not disagree.
	t.State = deriveTransferState(t, time.Now().UTC())
	jsonReply(w, 200, t)
}
func (h *Host) transferData(w http.ResponseWriter, r *http.Request) {
	id := transferID(r.URL.Path, "/data")
	t, saved, e := h.loadTransfer(id)
	if e != nil {
		fail(w, 404, errors.New("transfer not found"))
		return
	}
	if t.State != "staged" {
		fail(w, 409, fmt.Errorf("TRANSFER_STATE: transfer is %s", t.State))
		return
	}
	if t.Direction != "download" {
		fail(w, 409, errors.New("TRANSFER_STATE: not a download"))
		return
	}
	if time.Now().UTC().After(t.Expires) {
		h.db.Exec("DELETE FROM transfers WHERE k=?", id)
		fail(w, 410, errors.New("TRANSFER_EXPIRED"))
		return
	}
	off, e := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if e != nil {
		off = 0
	}
	if o, ok := h.transferOffsets[id]; ok && o > off {
		// A client re-reading behind the recorded progress still gets the
		// pinned bytes; the endpoint serves the source unchanged until it
		// finalizes and verifies.
		_ = o
	}
	c := h.conns[deviceKey(t.DeviceID, t.Route)]
	if !c.online(time.Now().UTC()) {
		fail(w, 409, errors.New("DEVICE_OFFLINE: re-open the transfer after the device reconnects"))
		return
	}
	gate := gateFor(id)
	tmu.Lock()
	if gate.busy {
		tmu.Unlock()
		fail(w, 409, errors.New("TRANSFER_BUSY"))
		return
	}
	gate.busy = true
	tmu.Unlock()
	h.mu.Unlock()
	req := t
	req.Offset = off
	ack, data, e := transferRoundTrip(c, "transfer-read", req, nil, 15*time.Second)
	h.mu.Lock()
	tmu.Lock()
	gate.busy = false
	delete(tgates, id)
	tmu.Unlock()
	if e == nil && ack.Error != "" {
		e = errors.New(ack.Error)
	}
	if e != nil {
		fail(w, 409, e)
		return
	}
	if ack.Offset > t.Offset {
		t.Offset = ack.Offset
		h.transferOffsets[id] = ack.Offset
		t.Updated = time.Now().UTC()
		if t.Offset >= t.Size || t.Offset-saved >= 4<<20 {
			h.saveTransfer(t)
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Offset", strconv.FormatInt(off, 10))
	w.Header().Set("X-Offset-End", strconv.FormatInt(ack.Offset, 10))
	w.WriteHeader(200)
	w.Write(data)
}

// listTransfers is the progress channel view: current transfer records with
// live in-memory offsets merged over the last persisted ones, newest first.
func (h *Host) listTransfers(w http.ResponseWriter, r *http.Request) {
	q, e := parseTransferListQuery(r)
	if e != nil {
		fail(w, 400, e)
		return
	}
	// Count in SQLite and materialize only the requested page. The previous
	// LIMIT 1000 silently omitted later history and loaded every row in memory.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	stateExpr := `CASE WHEN json_extract(data,'$.state') IN ('opening','staged') AND json_extract(data,'$.expires') > '0001-01-01T00:00:00Z' AND julianday(json_extract(data,'$.expires')) < julianday(?) THEN 'expired' ELSE json_extract(data,'$.state') END`
	var counts protocol.TransferCounts
	countSQL := `SELECT count(*), coalesce(sum(CASE WHEN state IN ('opening','staged') THEN 1 ELSE 0 END),0), coalesce(sum(CASE WHEN state='succeeded' THEN 1 ELSE 0 END),0), coalesce(sum(CASE WHEN state IN ('failed','aborted','expired') THEN 1 ELSE 0 END),0) FROM (SELECT ` + stateExpr + ` AS state FROM transfers)`
	if e = h.db.QueryRow(countSQL, now).Scan(&counts.Total, &counts.Active, &counts.Succeeded, &counts.Attention); e != nil {
		fail(w, 500, e)
		return
	}
	where := []string{"1=1"}
	args := []any{now}
	for _, filter := range []struct{ field, value string }{{"device_id", q.deviceID}, {"route", q.route}, {"direction", q.direction}} {
		if filter.value != "" {
			where = append(where, "json_extract(data,'$."+filter.field+"')=?")
			args = append(args, filter.value)
		}
	}
	switch q.state {
	case "":
	case "active":
		where = append(where, "state IN ('opening','staged')")
	case "attention":
		where = append(where, "state IN ('failed','aborted','expired')")
	default:
		where = append(where, "state=?")
		args = append(args, q.state)
	}
	from := ` FROM (SELECT k,data,` + stateExpr + ` AS state FROM transfers) WHERE ` + strings.Join(where, " AND ")
	var total int
	if e = h.db.QueryRow("SELECT count(*)"+from, args...).Scan(&total); e != nil {
		fail(w, 500, e)
		return
	}
	if q.offset > total {
		q.offset = total
	}
	args = append(args, q.limit, q.offset)
	rows, e := h.db.Query("SELECT data"+from+` ORDER BY json_extract(data,'$.created') DESC,k DESC LIMIT ? OFFSET ?`, args...)
	if e != nil {
		fail(w, 500, e)
		return
	}
	defer rows.Close()
	page := make([]protocol.Transfer, 0, q.limit)
	for rows.Next() {
		var b []byte
		var t protocol.Transfer
		if e = rows.Scan(&b); e == nil {
			e = json.Unmarshal(b, &t)
		}
		if e != nil {
			fail(w, 500, e)
			return
		}
		if o, ok := h.transferOffsets[t.ID]; ok && o > t.Offset {
			t.Offset = o
		}
		t.State = deriveTransferState(t, time.Now().UTC())
		page = append(page, t)
	}
	if e = rows.Err(); e != nil {
		fail(w, 500, e)
		return
	}
	result := protocol.TransferList{Transfers: page, Total: total, Offset: q.offset, Limit: q.limit, Counts: counts}
	jsonReply(w, 200, result)
}

// transferListQuery filters the retained-transfer list. The token vocabulary
// matches the job history surface on purpose: `active` is work still in flight
// and `attention` is work that stopped short of completion, so an operator
// learns one set of aggregate names, not two.
type transferListQuery struct {
	deviceID  string
	route     string
	direction string
	state     string
	limit     int
	offset    int
}

// parseTransferListQuery refuses unknown parameters and near-miss state or
// direction tokens instead of ignoring them: a typo must not quietly widen a
// filtered page into an unfiltered one.
func parseTransferListQuery(r *http.Request) (transferListQuery, error) {
	out := transferListQuery{limit: 50}
	if len(r.URL.RawQuery) > 4096 {
		return out, errors.New("query is too large")
	}
	for key, vals := range r.URL.Query() {
		value := ""
		if len(vals) > 0 {
			value = vals[0]
		}
		switch key {
		case "limit", "offset":
			if value == "" {
				return out, fmt.Errorf("%s must be an integer", key)
			}
			n, e := strconv.ParseUint(value, 10, 31)
			if e != nil {
				return out, fmt.Errorf("%s is outside the supported integer range", key)
			}
			if key == "limit" {
				if n < 1 || n > 500 {
					return out, fmt.Errorf("limit must be between 1 and 500")
				}
				out.limit = int(n)
			} else {
				out.offset = int(n)
			}
		case "device_id", "route":
			if len(value) > 256 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return out, fmt.Errorf("invalid %s", key)
			}
			if key == "device_id" {
				out.deviceID = value
			} else {
				out.route = value
			}
		case "direction":
			if value != "upload" && value != "download" {
				return out, fmt.Errorf("unknown transfer direction")
			}
			out.direction = value
		case "state":
			switch value {
			case "opening", "staged", "succeeded", "failed", "aborted", "expired", "active", "attention":
			default:
				return out, fmt.Errorf("unknown transfer state")
			}
			out.state = value
		default:
			return out, fmt.Errorf("unknown query parameter %s", key)
		}
	}
	return out, nil
}

// deriveTransferState reports what a stored record means now, not what it was
// called when it was written. A staged record whose expiry has passed is no
// longer in flight - the API refuses it with TRANSFER_EXPIRED and deletes it on
// the next chunk or final - so leaving it in the list as `staged` advertises
// live work that cannot be resumed. Derived at read time, exactly like the live
// offset overlay above; the stored record is not rewritten.
func deriveTransferState(t protocol.Transfer, now time.Time) string {
	if (t.State == "staged" || t.State == "opening") && !t.Expires.IsZero() && now.After(t.Expires) {
		return "expired"
	}
	return t.State
}
