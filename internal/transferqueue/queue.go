// Package transferqueue stores large client-side transfer backlogs on disk.
// The queue is private operator data; it contains paths but never credentials.
package transferqueue

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/thortain/tendril-public/internal/client"
	_ "modernc.org/sqlite"
)

type Item struct {
	Direction      string `json:"direction"`
	DeviceID       string `json:"device_id"`
	Route          string `json:"route"`
	Profile        string `json:"profile"`
	LocalPath      string `json:"local_path"`
	RemotePath     string `json:"remote_path"`
	Mode           string `json:"mode,omitempty"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty"`
}

func (v Item) validate() error {
	if (v.Direction != "upload" && v.Direction != "download") || v.DeviceID == "" || v.Route == "" || v.Profile == "" || !filepath.IsAbs(v.LocalPath) || v.RemotePath == "" {
		return errors.New("queue item requires direction, explicit device/route/profile and absolute local path")
	}
	if v.Direction == "download" && (v.Mode != "" || v.ExpectedSHA256 != "") {
		return errors.New("download cannot specify upload mode")
	}
	if v.Direction == "upload" && v.Mode != "" && v.Mode != "create" && v.Mode != "replace" {
		return errors.New("unsupported upload mode")
	}
	// A lost completion may outlive the broker's retained request ID. An
	// expected target hash prevents an old replacement from mutating it again.
	if v.Mode == "replace" {
		b, e := hex.DecodeString(v.ExpectedSHA256)
		if e != nil || len(b) != 32 || v.ExpectedSHA256 != strings.ToLower(v.ExpectedSHA256) {
			return errors.New("queued replacement requires an expected SHA-256")
		}
	} else if v.ExpectedSHA256 != "" {
		return errors.New("expected SHA-256 requires replace mode")
	}
	return nil
}

type Queue struct {
	db   *sql.DB
	path string
	id   string
}

func Open(path string) (*Queue, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("queue database path must be absolute")
	}
	empty := true
	if st, e := os.Lstat(path); e == nil {
		if !st.Mode().IsRegular() {
			return nil, errors.New("queue database must be a regular file")
		}
		empty = st.Size() == 0
	} else if !os.IsNotExist(e) {
		return nil, e
	} else {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, e
		}
		if e = f.Close(); e != nil {
			return nil, e
		}
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	var appID int
	if e = db.QueryRow("PRAGMA application_id").Scan(&appID); e != nil {
		db.Close()
		return nil, e
	}
	const queueApplicationID = 0x54445131
	if !empty && appID != queueApplicationID {
		db.Close()
		return nil, errors.New("existing database is not a Tendril transfer queue")
	}
	schema := `PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
PRAGMA application_id=0x54445131;
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY,v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS batches (id TEXT PRIMARY KEY,status TEXT NOT NULL,digest TEXT NOT NULL DEFAULT '',items INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS routes (k TEXT PRIMARY KEY,not_before INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0,last_served INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS items (seq INTEGER PRIMARY KEY,batch_id TEXT NOT NULL,line INTEGER NOT NULL,request_id TEXT NOT NULL UNIQUE,route_key TEXT NOT NULL,body BLOB NOT NULL,digest TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending_batch',attempts INTEGER NOT NULL DEFAULT 0,next_attempt INTEGER NOT NULL DEFAULT 0,last_error TEXT NOT NULL DEFAULT '',UNIQUE(batch_id,line));
CREATE INDEX IF NOT EXISTS queue_pending_idx ON items(state,route_key,next_attempt,seq);
CREATE INDEX IF NOT EXISTS queue_batch_state_idx ON items(batch_id,state,seq);`
	if _, e = db.Exec(schema); e != nil {
		db.Close()
		return nil, e
	}
	id := make([]byte, 16)
	if _, e = rand.Read(id); e != nil {
		db.Close()
		return nil, e
	}
	if _, e = db.Exec("INSERT OR IGNORE INTO meta(k,v) VALUES('id',?)", hex.EncodeToString(id)); e != nil {
		db.Close()
		return nil, e
	}
	q := &Queue{db: db, path: path}
	if e = db.QueryRow("SELECT v FROM meta WHERE k='id'").Scan(&q.id); e != nil {
		db.Close()
		return nil, e
	}
	return q, nil
}
func (q *Queue) Close() error { return q.db.Close() }

// ImportJSONL commits bounded chunks but does not dispatch an incomplete batch.
// Repeating a completed batch verifies exact input and does not add duplicates.
func (q *Queue) ImportJSONL(ctx context.Context, batch string, input io.Reader) (int64, error) {
	if batch == "" || len(batch) > 128 {
		return 0, errors.New("stable batch ID required (1..128 characters)")
	}
	unlock, lockErr := lock(q.path + ".import.lock")
	if lockErr != nil {
		return 0, fmt.Errorf("another queue import is active: %w", lockErr)
	}
	defer unlock()
	var status, priorDigest string
	var priorCount int64
	err := q.db.QueryRowContext(ctx, "SELECT status,digest,items FROM batches WHERE id=?", batch).Scan(&status, &priorDigest, &priorCount)
	if err == sql.ErrNoRows {
		_, err = q.db.ExecContext(ctx, "INSERT INTO batches(id,status) VALUES(?,'importing')", batch)
		status = "importing"
	}
	if err != nil {
		return 0, err
	}
	if status != "ready" && status != "importing" {
		return 0, errors.New("invalid batch state")
	}
	reader := bufio.NewReaderSize(input, (1<<20)+1)
	hasher := sha256.New()
	var count int64
	type prepared struct {
		line               int64
		rid, route, digest string
		body               []byte
	}
	pending := make([]prepared, 0, 500)
	pendingBytes := 0
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		tx, e := q.db.BeginTx(ctx, nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		for _, item := range pending {
			if _, e = tx.ExecContext(ctx, "INSERT OR IGNORE INTO routes(k) VALUES(?)", item.route); e != nil {
				return e
			}
			res, e := tx.ExecContext(ctx, "INSERT INTO items(batch_id,line,request_id,route_key,body,digest,state) VALUES(?,?,?,?,?,?,'pending_batch') ON CONFLICT(batch_id,line) DO NOTHING", batch, item.line, item.rid, item.route, item.body, item.digest)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil {
				return e
			}
			if n == 0 {
				var old string
				if e = tx.QueryRowContext(ctx, "SELECT digest FROM items WHERE batch_id=? AND line=?", batch, item.line).Scan(&old); e != nil || old != item.digest {
					return errors.New("batch input changed while resuming")
				}
			}
		}
		if e = tx.Commit(); e != nil {
			return e
		}
		pending = pending[:0]
		pendingBytes = 0
		return nil
	}
	for {
		line, e := reader.ReadSlice('\n')
		if e == bufio.ErrBufferFull || len(line) > 1<<20 {
			return count, errors.New("individual manifest entry exceeds 1 MiB")
		}
		if len(line) > 0 {
			_, _ = hasher.Write(line)
			count++
			var item Item
			dec := json.NewDecoder(strings.NewReader(string(line)))
			dec.DisallowUnknownFields()
			if er := dec.Decode(&item); er != nil {
				return count, fmt.Errorf("invalid manifest entry %d", count)
			}
			var extra any
			if er := dec.Decode(&extra); er != io.EOF {
				return count, fmt.Errorf("invalid manifest entry %d", count)
			}
			if er := item.validate(); er != nil {
				return count, fmt.Errorf("entry %d: %w", count, er)
			}
			if status == "importing" {
				body, _ := json.Marshal(item)
				sum := sha256.Sum256(body)
				fingerprint := hex.EncodeToString(sum[:])
				routeData, _ := json.Marshal([]string{item.DeviceID, item.Route, item.Profile})
				routeHash := sha256.Sum256(routeData)
				routeKey := hex.EncodeToString(routeHash[:])
				ridHash := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", q.id, batch, count)))
				rid := "queued-" + hex.EncodeToString(ridHash[:])
				pending = append(pending, prepared{line: count, rid: rid, route: routeKey, digest: fingerprint, body: body})
				pendingBytes += len(body)
				if len(pending) >= 500 || pendingBytes >= 4<<20 {
					if er := flush(); er != nil {
						return count, er
					}
				}
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return count, e
		}
	}
	if err = flush(); err != nil {
		return count, err
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if status == "ready" {
		if priorDigest != digest || priorCount != count {
			return count, errors.New("completed batch ID is bound to different input")
		}
		return count, nil
	}
	// An interrupted earlier import can have persisted a longer suffix. It is
	// never safe to make that unseen suffix executable.
	var stored int64
	if err = q.db.QueryRowContext(ctx, "SELECT count(*) FROM items WHERE batch_id=?", batch).Scan(&stored); err != nil {
		return count, err
	}
	if stored != count {
		return count, errors.New("resumed batch length differs from retained input")
	}
	// Promote bounded chunks while the batch remains non-dispatchable. A crash
	// during promotion is safely resumed; only the final flag enables workers.
	for {
		res, e := q.db.ExecContext(ctx, "UPDATE items SET state='queued' WHERE seq IN (SELECT seq FROM items WHERE batch_id=? AND state='pending_batch' LIMIT 5000)", batch)
		if e != nil {
			return count, e
		}
		n, e := res.RowsAffected()
		if e != nil {
			return count, e
		}
		if n == 0 {
			break
		}
	}
	_, err = q.db.ExecContext(ctx, "UPDATE batches SET status='ready',digest=?,items=? WHERE id=? AND status='importing'", digest, count, batch)
	return count, err
}

type Counts struct {
	PendingImport     int64 `json:"pending_import"`
	Queued            int64 `json:"queued"`
	Running           int64 `json:"running"`
	Succeeded         int64 `json:"succeeded"`
	Attention         int64 `json:"attention"`
	IncompleteBatches int64 `json:"incomplete_batches"`
}

func (q *Queue) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	e := q.db.QueryRowContext(ctx, `SELECT coalesce(sum(state='pending_batch'),0),coalesce(sum(state='queued'),0),coalesce(sum(state='running'),0),coalesce(sum(state='succeeded'),0),coalesce(sum(state='attention'),0) FROM items`).Scan(&c.PendingImport, &c.Queued, &c.Running, &c.Succeeded, &c.Attention)
	if e != nil {
		return c, e
	}
	e = q.db.QueryRowContext(ctx, "SELECT count(*) FROM batches WHERE status!='ready'").Scan(&c.IncompleteBatches)
	return c, e
}

type Entry struct {
	Sequence    int64  `json:"sequence"`
	Batch       string `json:"batch"`
	Line        int64  `json:"line"`
	RequestID   string `json:"request_id"`
	Item        Item   `json:"item"`
	State       string `json:"state"`
	Attempts    int    `json:"attempts"`
	NextAttempt int64  `json:"next_attempt_unix,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

// List uses a stable sequence cursor, not an ever-growing offset or all-row
// materialization. Paths are operator data and should remain in the local UI.
func (q *Queue) List(ctx context.Context, state string, after int64, limit int) ([]Entry, error) {
	if after < 0 || limit < 1 || limit > 500 {
		return nil, errors.New("invalid queue page")
	}
	if state != "" && state != "pending_batch" && state != "queued" && state != "running" && state != "succeeded" && state != "attention" {
		return nil, errors.New("invalid queue state")
	}
	query := `SELECT seq,batch_id,line,request_id,body,state,attempts,next_attempt,last_error FROM items WHERE seq>?`
	args := []any{after}
	if state != "" {
		query += " AND state=?"
		args = append(args, state)
	}
	query += " ORDER BY seq LIMIT ?"
	args = append(args, limit)
	rows, err := q.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]Entry, 0, limit)
	for rows.Next() {
		var v Entry
		var b []byte
		if err = rows.Scan(&v.Sequence, &v.Batch, &v.Line, &v.RequestID, &b, &v.State, &v.Attempts, &v.NextAttempt, &v.LastError); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &v.Item); err != nil {
			return nil, err
		}
		page = append(page, v)
	}
	return page, rows.Err()
}

// Retry is an explicit operator action and preserves the exact request ID.
func (q *Queue) Retry(ctx context.Context, seq int64) error {
	if seq < 1 {
		return errors.New("queue sequence required")
	}
	r, e := q.db.ExecContext(ctx, "UPDATE items SET state='queued',next_attempt=0,last_error='' WHERE seq=? AND state='attention'", seq)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return errors.New("attention item not found")
	}
	return nil
}

func (v Item) options(id string) client.TransferOptions {
	return client.TransferOptions{RequestID: id, DeviceID: v.DeviceID, Route: v.Route, Profile: v.Profile, LocalPath: v.LocalPath, RemotePath: v.RemotePath, Mode: v.Mode, ExpectedSHA256: v.ExpectedSHA256}
}
