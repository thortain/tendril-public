package transferqueue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/protocol"
)

type Executor interface {
	TransferUpload(context.Context, client.TransferOptions) (protocol.Transfer, error)
	TransferDownload(context.Context, client.TransferOptions) (protocol.Transfer, error)
}

// Run holds a cross-process lock until every local worker has stopped. Only
// after acquiring it may a subsequent process recover interrupted rows.
func (q *Queue) Run(ctx context.Context, executor Executor, workers int, watch bool) error {
	if workers < 1 || workers > 20 {
		return errors.New("workers must be between 1 and 20")
	}
	unlock, err := lock(q.path + ".worker.lock")
	if err != nil {
		return fmt.Errorf("another queue dispatcher is active: %w", err)
	}
	defer unlock()
	if _, err = q.db.ExecContext(ctx, "UPDATE items SET state='queued' WHERE state='running'"); err != nil {
		return err
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e := q.work(child, executor, watch); e != nil {
				select {
				case errs <- e:
				default:
				}
				cancel()
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil && !errors.Is(e, context.Canceled) {
			return e
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func (q *Queue) work(ctx context.Context, executor Executor, watch bool) error {
	for {
		seq, routeKey, rid, body, err := q.claim(ctx)
		if err == sql.ErrNoRows {
			if !watch {
				return nil
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
				continue
			}
		}
		if err != nil {
			return err
		}
		var item Item
		if json.Unmarshal(body, &item) != nil || item.validate() != nil {
			if _, err := q.db.ExecContext(ctx, "UPDATE items SET state='attention',last_error='invalid retained queue item' WHERE seq=? AND state='running'", seq); err != nil {
				return err
			}
			continue
		}
		if item.Direction == "upload" {
			_, err = executor.TransferUpload(ctx, item.options(rid))
		} else {
			_, err = executor.TransferDownload(ctx, item.options(rid))
		}
		state, reason := "succeeded", ""
		retry := false
		if err != nil {
			state, reason = "attention", errorCategory(err)
			if transient(err) {
				state, reason = "queued", "temporarily unavailable; retrying same request ID"
				retry = true
			}
		}
		// Finish the durable receipt even after cancellation. A wall-clock limit
		// here can discard a completed result while waiting behind local writers.
		// The dispatcher keeps its lock until this transaction has returned.
		saveErr := q.finish(context.WithoutCancel(ctx), seq, routeKey, state, reason, retry)
		if saveErr != nil {
			return saveErr
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

// Choose a runnable route before selecting a file. An offline route therefore
// backs off once rather than issuing a request for every file in its backlog.
func (q *Queue) claim(ctx context.Context) (int64, string, string, []byte, error) {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", "", nil, err
	}
	defer tx.Rollback()
	now := time.Now()
	var route string
	err = tx.QueryRowContext(ctx, `SELECT r.k FROM routes r WHERE r.not_before<=? AND EXISTS (SELECT 1 FROM items i JOIN batches b ON b.id=i.batch_id WHERE i.state='queued' AND i.route_key=r.k AND i.next_attempt<=? AND b.status='ready') ORDER BY r.last_served,r.k LIMIT 1`, now.Unix(), now.Unix()).Scan(&route)
	if err != nil {
		return 0, "", "", nil, err
	}
	var seq int64
	var rid string
	var body []byte
	err = tx.QueryRowContext(ctx, `UPDATE items SET state='running',attempts=attempts+1 WHERE seq=(SELECT i.seq FROM items i JOIN batches b ON b.id=i.batch_id WHERE i.state='queued' AND i.route_key=? AND i.next_attempt<=? AND b.status='ready' ORDER BY i.next_attempt,i.seq LIMIT 1) RETURNING seq,request_id,body`, route, now.Unix()).Scan(&seq, &rid, &body)
	if err != nil {
		return 0, "", "", nil, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE routes SET last_served=? WHERE k=?", now.UnixNano(), route); err != nil {
		return 0, "", "", nil, err
	}
	if err = tx.Commit(); err != nil {
		return 0, "", "", nil, err
	}
	return seq, route, rid, body, nil
}

func (q *Queue) finish(ctx context.Context, seq int64, route, state, reason string, retry bool) error {
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var next int64
	if retry {
		var failures int
		if err = tx.QueryRowContext(ctx, "UPDATE routes SET failures=failures+1 WHERE k=? RETURNING failures", route).Scan(&failures); err != nil {
			return err
		}
		delay := 5 * time.Second
		for i := 1; i < failures && delay < 5*time.Minute; i++ {
			delay *= 2
		}
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
		next = time.Now().Add(delay).Unix()
		if _, err = tx.ExecContext(ctx, "UPDATE routes SET not_before=max(not_before,?) WHERE k=?", next, route); err != nil {
			return err
		}
	} else if state == "succeeded" {
		if _, err = tx.ExecContext(ctx, "UPDATE routes SET failures=0,not_before=0 WHERE k=?", route); err != nil {
			return err
		}
	}
	r, err := tx.ExecContext(ctx, "UPDATE items SET state=?,last_error=?,next_attempt=? WHERE seq=? AND state='running'", state, reason, next, seq)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("claimed queue item changed")
	}
	return tx.Commit()
}

func errorCategory(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "source or destination path unavailable"
	}
	if errors.Is(err, os.ErrPermission) {
		return "filesystem permission denied"
	}
	for _, code := range []string{"PERMISSION_DENIED", "IDEMPOTENCE_CONFLICT", "TRANSFER_TARGET_EXISTS", "TRANSFER_EXPIRED", "TRANSFER_CHANGED", "TRANSFER_SIZE_RANGE", "UPLOAD_SIZE", "TRANSFER_PLACEMENT"} {
		if strings.Contains(err.Error(), code) {
			return code
		}
	}
	return "transfer requires operator review"
}

func transient(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) && (httpErr.Status == 429 || httpErr.Status == 502 || httpErr.Status == 503 || httpErr.Status == 504) {
		return true
	}
	message := err.Error()
	for _, s := range []string{"DEVICE_OFFLINE", "TRANSFER_BUSY", "TRANSFER_DESYNC", "BACKPRESSURE", "TRANSFER_ACK_TIMEOUT", "device stream busy"} {
		if strings.Contains(message, s) {
			return true
		}
	}
	return false
}
