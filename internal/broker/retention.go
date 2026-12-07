package broker

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

const jobRecordLimit = 1000
const jobByteLimit = 128 << 20
const pendingJobBytes = 2 << 20
const receiptRecordLimit = 100000
const receiptByteLimit = 32 << 20

// Receipts retain request identity independently of the much smaller full-result
// cache. Pressure must never turn an acknowledged mutation into a fresh request.
const receiptSchema = `
CREATE TABLE IF NOT EXISTS job_receipts (
 k TEXT PRIMARY KEY, request_id TEXT UNIQUE NOT NULL, digest TEXT NOT NULL,
 data BLOB NOT NULL, record_digest TEXT NOT NULL);
CREATE VIEW IF NOT EXISTS job_history AS
 SELECT k,request_id,digest,data FROM jobs UNION ALL
 SELECT k,request_id,digest,data FROM job_receipts;
CREATE TRIGGER IF NOT EXISTS jobs_receipt_guard BEFORE INSERT ON jobs
 WHEN EXISTS (SELECT 1 FROM job_receipts WHERE k=NEW.k OR request_id=NEW.request_id)
 BEGIN SELECT RAISE(ABORT,'retained request receipt exists'); END;
`

// A terminal label alone is insufficient: unknown effects and recovered work
// awaiting reconciliation are evidence, not disposable history. Keep update
// acceptances through their dispatch deadline, when the updater may still need
// to report the attempt identity.
func prunableJob(j protocol.Job, now time.Time) bool {
	return protocol.Terminal(j.State) && j.State != "outcome_unknown" && !j.RecoveryPending &&
		(j.Request.Operation != "agent.update" || !now.Before(j.Expires))
}

func (h *Host) retentionCutoff(now time.Time) time.Time {
	hours := h.cfg.RetentionHours
	if hours <= 0 {
		hours = 720
	}
	return now.Add(-time.Duration(hours) * time.Hour)
}

func recordDigest(j protocol.Job) string {
	if j.HistoryPruned {
		return j.ResultDigest
	}
	return protocol.RecordDigest(j)
}

func compactReceipt(j protocol.Job) protocol.Job {
	j = protocol.ResultReceipt(j)
	// Keep the target and outcome, not command arguments, environment, file
	// payloads, output, or directory listings. The original digest remains the
	// authority for matching retries; this reduced Request is not executable.
	r := j.Request
	j.Request = protocol.Request{Version: r.Version, RequestID: r.RequestID, DeviceID: r.DeviceID,
		Route: r.Route, Profile: r.Profile, Operation: r.Operation, TimeoutMS: r.TimeoutMS}
	j.HistoryPruned = true
	j.Result = protocol.Result{ExitCode: j.Result.ExitCode, Encoding: j.Result.Encoding,
		Termination: j.Result.Termination, SHA256: j.Result.SHA256, Size: j.Result.Size,
		Truncated: true, Error: "RESULT_PRUNED: retained outcome and request identity only; full request and output reclaimed under storage pressure; do not re-execute"}
	return j
}

type capacityError struct{ reason string }

func (e *capacityError) Error() string { return "RESOURCE_LIMIT: " + e.reason }

// makeJobRoom is called inside the admission/sweep transaction with h.mu held.
// All compactions roll back if the pending admission cannot fit. Only full jobs
// enter dispatch/reconciliation scans; receipts remain available to lookups and
// request-id deduplication through job_history.
func (h *Host) makeJobRoom(tx *sql.Tx, recovered bool, extraCount int, extraBytes int64, extraPending int, now time.Time) (int, error) {
	pool := "coalesce(json_extract(data,'$.dispatch_state'),'')<>'recovered'"
	if recovered {
		pool = "json_extract(data,'$.dispatch_state')='recovered'"
	}
	var count, pending int
	var total int64
	err := tx.QueryRow(`SELECT count(*),coalesce(sum(length(data)),0),
 coalesce(sum(CASE WHEN json_extract(data,'$.state') IN `+activeJobStates+` THEN 1 ELSE 0 END),0)
 FROM jobs WHERE `+pool).Scan(&count, &total, &pending)
	if err != nil {
		return 0, err
	}
	needsSpace := func() bool {
		return count+extraCount > jobRecordLimit || total+extraBytes+int64(pending+extraPending)*pendingJobBytes >= jobByteLimit
	}
	if !needsSpace() {
		return 0, nil
	}
	// Expiry is the existing retention window, measured from the original
	// observation. Lookup and compaction do not renew the replay guarantee.
	if _, err = tx.Exec("DELETE FROM job_receipts WHERE julianday(json_extract(data,'$.updated')) < julianday(?)", h.retentionCutoff(now).Format(time.RFC3339Nano)); err != nil {
		return 0, err
	}
	var receipts int
	var receiptBytes int64
	if err = tx.QueryRow("SELECT count(*),coalesce(sum(length(data)+length(record_digest)+length(k)+length(request_id)+length(digest)),0) FROM job_receipts").Scan(&receipts, &receiptBytes); err != nil {
		return 0, err
	}
	rows, err := tx.Query(`SELECT k FROM jobs WHERE ` + pool + ` AND
 json_extract(data,'$.state') IN ('succeeded','failed','cancelled','timed_out','expired')
 AND coalesce(json_extract(data,'$.recovery_pending'),0)=0
 ORDER BY julianday(json_extract(data,'$.updated')),k`)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	compacted := 0
	for _, id := range ids {
		if !needsSpace() {
			break
		}
		var original []byte
		if err = tx.QueryRow("SELECT data FROM jobs WHERE k=?", id).Scan(&original); err != nil {
			return 0, err
		}
		var j protocol.Job
		if err = json.Unmarshal(original, &j); err != nil {
			return 0, err
		}
		if !prunableJob(j, now) {
			continue
		}
		if j.Updated.Before(h.retentionCutoff(now)) {
			// The existing age contract has already expired this identity. Do
			// not spend receipt space on it merely because the timer is later.
			if _, err = tx.Exec("DELETE FROM jobs WHERE k=?", j.ID); err != nil {
				return 0, err
			}
			count--
			total -= int64(len(original))
			compacted++
			continue
		}
		b, err := json.Marshal(compactReceipt(j))
		if err != nil {
			return 0, err
		}
		hash := recordDigest(j)
		size := int64(len(b) + len(hash) + len(j.ID) + len(j.Request.RequestID) + len(j.Digest))
		if receipts+1 > receiptRecordLimit || receiptBytes+size > receiptByteLimit {
			return compacted, &capacityError{"broker request receipt capacity exhausted; export history and reconcile retention; no job admitted"}
		}
		if _, err = tx.Exec("INSERT INTO job_receipts(k,request_id,digest,data,record_digest) VALUES(?,?,?,?,?)", j.ID, j.Request.RequestID, j.Digest, b, hash); err != nil {
			return 0, err
		}
		if _, err = tx.Exec("DELETE FROM jobs WHERE k=?", j.ID); err != nil {
			return 0, err
		}
		count--
		total -= int64(len(original))
		receipts++
		receiptBytes += size
		compacted++
	}
	if needsSpace() {
		reason := "protected job bytes and pending result reservations"
		if count+extraCount > jobRecordLimit {
			reason = "protected job count"
		}
		return compacted, &capacityError{fmt.Sprintf("broker %s exhausted; active or unresolved work cannot be reclaimed; no job admitted", reason)}
	}
	return compacted, nil
}

func (h *Host) admitJob(j protocol.Job) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Signed-update supervisor attempts are independently authenticated,
	// deduplicated and limited to one outstanding attempt per device by the
	// supervisor path. Ordinary retained work must not strand the repair path.
	// They still use the same durable unique request-id transaction and fail if
	// storage itself is unavailable; no existing evidence is removed.
	if !j.Supervisor || j.Request.Operation != "agent.update" {
		if _, err = h.makeJobRoom(tx, false, 1, int64(len(b)), 1, time.Now().UTC()); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT INTO jobs(k,request_id,digest,data) VALUES(?,?,?,?)", j.ID, j.Request.RequestID, j.Digest, b); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *Host) sweepJobs(now time.Time) (int, error) {
	jobs, err := h.allJobs()
	if err != nil {
		return 0, err
	}
	tx, err := h.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	removed := 0
	cutoff := h.retentionCutoff(now)
	for _, j := range jobs {
		if prunableJob(j, now) && j.Updated.Before(cutoff) {
			if _, err = tx.Exec("DELETE FROM jobs WHERE k=?", j.ID); err != nil {
				return 0, err
			}
			removed++
		}
	}
	res, err := tx.Exec("DELETE FROM job_receipts WHERE julianday(json_extract(data,'$.updated')) < julianday(?)", cutoff.Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	removed += int(n)
	for _, recovered := range []bool{false, true} {
		n, err := h.makeJobRoom(tx, recovered, 0, 0, 0, now)
		var capacity *capacityError
		if err != nil && !errors.As(err, &capacity) {
			return 0, err
		}
		// Sweeps are best-effort when protected work alone exceeds the bound.
		// Admissions instead roll back all reclamation and fail closed.
		removed += n
	}
	if _, err = tx.Exec("DELETE FROM job_aliases WHERE NOT EXISTS (SELECT 1 FROM job_history WHERE job_history.k=job_aliases.job_id)"); err != nil {
		return 0, err
	}
	return removed, tx.Commit()
}

// validateReceiptReplay accepts an identical endpoint replay without rebuilding
// its pruned output. Endpoint receipts must also retain the exact outcome summary.
func (h *Host) validateReceiptReplay(old, in protocol.Job) error {
	var hash string
	if err := h.db.QueryRow("SELECT record_digest FROM job_receipts WHERE k=?", old.ID).Scan(&hash); err != nil {
		return err
	}
	if in.Seq >= old.Seq && (in.Seq != old.Seq || recordDigest(in) != hash) {
		return errors.New("conflicting replay for compacted record")
	}
	if in.HistoryPruned && protocol.Digest([]any{old.State, old.Identity, old.Result}) != protocol.Digest([]any{in.State, in.Identity, in.Result}) {
		return errors.New("conflicting compacted outcome")
	}
	return nil
}

// JobCapacity is logical storage accounting, not SQLite file size (WAL and
// reusable pages can be larger). The original full-result limits are unchanged.
type JobCapacity struct {
	FullRecords         int   `json:"full_records"`
	FullBytes           int64 `json:"full_bytes"`
	Pending             int   `json:"pending"`
	RecordLimit         int   `json:"record_limit"`
	ByteLimit           int64 `json:"byte_limit"`
	PendingReserveBytes int64 `json:"pending_reserve_bytes"`
	Receipts            int   `json:"receipts"`
	ReceiptBytes        int64 `json:"receipt_bytes"`
	ReceiptRecordLimit  int   `json:"receipt_record_limit"`
	ReceiptByteLimit    int64 `json:"receipt_byte_limit"`
}

func (h *Host) jobCapacity() (JobCapacity, error) {
	c := JobCapacity{RecordLimit: jobRecordLimit, ByteLimit: jobByteLimit, PendingReserveBytes: pendingJobBytes,
		ReceiptRecordLimit: receiptRecordLimit, ReceiptByteLimit: receiptByteLimit}
	err := h.db.QueryRow(`SELECT count(*),coalesce(sum(length(data)),0),
 coalesce(sum(CASE WHEN json_extract(data,'$.state') IN `+activeJobStates+` THEN 1 ELSE 0 END),0)
 FROM jobs WHERE coalesce(json_extract(data,'$.dispatch_state'),'')<>'recovered'`).Scan(&c.FullRecords, &c.FullBytes, &c.Pending)
	if err == nil {
		err = h.db.QueryRow("SELECT count(*),coalesce(sum(length(data)+length(record_digest)+length(k)+length(request_id)+length(digest)),0) FROM job_receipts").Scan(&c.Receipts, &c.ReceiptBytes)
	}
	return c, err
}
