package broker

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

const recoveryRecordLimit = 1000
const recoveryByteLimit = 128 << 20

func recoveredRecord(in protocol.Job) protocol.Job {
	in.DispatchState = "recovered"
	in.RecoveryPending = !protocol.Terminal(in.State)
	if in.RecoveryPending {
		in.State = "outcome_unknown"
		in.Result.Error = "RECOVERED_NONTERMINAL: retained observation only; waiting for the endpoint result; do not resubmit"
	}
	if in.Created.IsZero() {
		in.Created = time.Now().UTC()
	}
	if in.Updated.IsZero() {
		in.Updated = time.Now().UTC()
	}
	return in
}

// persistRecoveredJob runs with h.mu held. Recovery has a separate bounded
// allowance from new-work admission. No record is acknowledged before commit.
// A same-request placeholder can be replaced only when never dispatched; its
// public ID remains a lookup alias for the original endpoint job.
func (h *Host) persistRecoveredJob(in protocol.Job) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	tx, err := h.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	var total int64
	if err = tx.QueryRow("SELECT count(*),coalesce(sum(length(data)),0) FROM jobs WHERE json_extract(data,'$.dispatch_state')='recovered' AND k<>?", in.ID).Scan(&count, &total); err != nil {
		return err
	}
	if !in.HistoryPruned && (count >= recoveryRecordLimit || total+int64(len(b)) > recoveryByteLimit) {
		return errors.New("RECOVERY_LIMIT: retained history is full; preserve the endpoint journal and reconcile retention before reconnecting")
	}
	var existing []byte
	err = tx.QueryRow("SELECT data FROM job_history WHERE request_id=?", in.Request.RequestID).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		var old protocol.Job
		if err = json.Unmarshal(existing, &old); err != nil {
			return err
		}
		if old.ID != in.ID {
			if old.Digest != in.Digest || old.State != "queued" || old.Seq != 0 || old.DispatchState != "never" {
				return errors.New("RECOVERY_REQUEST_CONFLICT: retained request has a different or possibly issued job; operator reconciliation required")
			}
			if _, err = tx.Exec("DELETE FROM jobs WHERE k=?", old.ID); err != nil {
				return err
			}
			if _, err = tx.Exec("INSERT INTO job_aliases(k,job_id) VALUES(?,?)", old.ID, in.ID); err != nil {
				return err
			}
		}
	}
	if in.HistoryPruned {
		// Recovery receipts are non-executable and use the existing bounded
		// identity pool. A collision/alias and the receipt commit are one transaction.
		in = compactReceipt(in)
		b, err = json.Marshal(in)
		if err != nil {
			return err
		}
		if err = tx.QueryRow("SELECT count(*),coalesce(sum(length(data)+length(record_digest)+length(k)+length(request_id)+length(digest)),0) FROM job_receipts").Scan(&count, &total); err != nil {
			return err
		}
		if count >= receiptRecordLimit || total+int64(len(b)+len(in.ResultDigest)+len(in.ID)+len(in.Request.RequestID)+len(in.Digest)) > receiptByteLimit {
			return errors.New("RECOVERY_LIMIT: retained receipt capacity; no history acknowledged")
		}
		if _, err = tx.Exec("DELETE FROM jobs WHERE k=?", in.ID); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO job_receipts(k,request_id,digest,data,record_digest) VALUES(?,?,?,?,?)", in.ID, in.Request.RequestID, in.Digest, b, in.ResultDigest); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err = tx.Exec("INSERT INTO jobs(k,request_id,digest,data) VALUES(?,?,?,?) ON CONFLICT(k) DO UPDATE SET data=excluded.data", in.ID, in.Request.RequestID, in.Digest, b); err != nil {
		return err
	}
	return tx.Commit()
}
