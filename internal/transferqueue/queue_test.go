package transferqueue

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/protocol"
)

func TestOpenRejectsUnrelatedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE unrelated(value TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(path); err == nil {
		t.Fatal("unrelated database was adopted")
	}
}

func TestClaimUsesIndexedQueueOrder(t *testing.T) {
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	rows, e := q.db.Query(`EXPLAIN QUERY PLAN SELECT i.seq FROM items i JOIN batches b ON b.id=i.batch_id WHERE i.state='queued' AND i.route_key=? AND i.next_attempt<=? AND b.status='ready' ORDER BY i.next_attempt,i.seq LIMIT 1`, "fixture", time.Now().Unix())
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	indexFound := false
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if e = rows.Scan(&id, &parent, &unused, &detail); e != nil {
			t.Fatal(e)
		}
		if strings.Contains(detail, "queue_pending_idx") {
			indexFound = true
		}
		if strings.Contains(detail, "TEMP B-TREE") {
			t.Fatal("claim sorts the backlog")
		}
	}
	if e = rows.Err(); e != nil {
		t.Fatal(e)
	}
	if !indexFound {
		t.Fatal("claim does not use the pending index")
	}
}

func fixtureItem(t *testing.T) Item {
	t.Helper()
	return Item{Direction: "upload", DeviceID: "fixture", Route: "native", Profile: "operator", LocalPath: filepath.Join(t.TempDir(), "payload"), RemotePath: "/fixture/payload", Mode: "create"}
}
func line(t *testing.T, v Item) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b) + "\n"
}

type fakeExecutor struct {
	mu      sync.Mutex
	calls   map[string]int
	offline bool
}

type blockingExecutor struct {
	started chan struct{}
	release chan struct{}
}

func (f *blockingExecutor) TransferUpload(ctx context.Context, _ client.TransferOptions) (protocol.Transfer, error) {
	close(f.started)
	select {
	case <-f.release:
		return protocol.Transfer{State: "succeeded"}, nil
	case <-ctx.Done():
		return protocol.Transfer{}, ctx.Err()
	}
}
func (f *blockingExecutor) TransferDownload(ctx context.Context, o client.TransferOptions) (protocol.Transfer, error) {
	return f.TransferUpload(ctx, o)
}

func TestOnlyOneDispatcherAndRecoveryPreservesRequest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	q, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	if _, e = q.ImportJSONL(context.Background(), "a", strings.NewReader(line(t, fixtureItem(t)))); e != nil {
		t.Fatal(e)
	}
	f := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- q.Run(context.Background(), f, 1, false) }()
	select {
	case <-f.started:
	case err := <-done:
		t.Fatalf("dispatcher stopped before executing: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("dispatcher did not start")
	}
	other, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	if e = other.Run(context.Background(), &fakeExecutor{}, 1, false); e == nil {
		t.Fatal("second dispatcher was allowed")
	}
	close(f.release)
	if e = <-done; e != nil {
		t.Fatal(e)
	}
	page, e := q.List(context.Background(), "succeeded", 0, 1)
	if e != nil || len(page) != 1 {
		t.Fatal("completion not retained", e)
	}
}

func TestCompletedTransferWaitsForContendedReceiptAfterCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	q, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	if _, err = q.ImportJSONL(context.Background(), "receipt", strings.NewReader(line(t, fixtureItem(t)))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- q.Run(ctx, f, 1, false) }()
	select {
	case <-f.started:
	case err := <-done:
		t.Fatalf("dispatcher stopped before execution: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("dispatcher did not start")
	}
	// Occupy the single database connection while the transfer succeeds. This
	// models a slow local writer, without modifying SQLite's durability policy.
	held, err := q.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	before := q.db.Stats().WaitCount
	close(f.release)
	for deadline := time.Now().Add(10 * time.Second); q.db.Stats().WaitCount == before; {
		if time.Now().After(deadline) {
			t.Fatal("completion did not reach persistence")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	// Exceed the previous ten-second receipt limit. Completion must retain the
	// dispatcher lock and wait, rather than discard the successful result.
	select {
	case err := <-done:
		t.Fatalf("dispatcher abandoned its pending receipt: %v", err)
	case <-time.After(11 * time.Second):
	}
	if err = held.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("caller cancellation not returned after saving: %v", err)
	}
	page, err := q.List(context.Background(), "succeeded", 0, 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("successful receipt missing: %v %v", page, err)
	}
	if err = q.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	next := &fakeExecutor{}
	if err = reopened.Run(context.Background(), next, 1, false); err != nil || len(next.calls) != 0 {
		t.Fatalf("completed transfer dispatched again after reopen: calls=%v error=%v", next.calls, err)
	}
}

func TestSlowImportDoesNotBlockReadyWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queue.db")
	q, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	item := fixtureItem(t)
	manifest := line(t, item)
	if _, err = q.ImportJSONL(context.Background(), "ready", strings.NewReader(manifest)); err != nil {
		t.Fatal(err)
	}
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() { _, e := other.ImportJSONL(context.Background(), "slow", reader); done <- e }()
	if _, err = io.WriteString(writer, manifest); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err = q.Run(ctx, &fakeExecutor{}, 1, false); err != nil {
		t.Fatalf("ready work blocked by slow import: %v", err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func (f *fakeExecutor) TransferUpload(_ context.Context, o client.TransferOptions) (protocol.Transfer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[o.RequestID]++
	if f.offline {
		return protocol.Transfer{}, errors.New("DEVICE_OFFLINE")
	}
	return protocol.Transfer{State: "succeeded"}, nil
}
func (f *fakeExecutor) TransferDownload(ctx context.Context, o client.TransferOptions) (protocol.Transfer, error) {
	return f.TransferUpload(ctx, o)
}

func TestImportResumeAndImmutableBatch(t *testing.T) {
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	item := fixtureItem(t)
	entry := line(t, item)
	partial := strings.Repeat(entry, 500) + "{bad}\n"
	if _, e = q.ImportJSONL(context.Background(), "batch-a", strings.NewReader(partial)); e == nil {
		t.Fatal("invalid input accepted")
	}
	f := &fakeExecutor{}
	if e = q.Run(context.Background(), f, 2, false); e != nil {
		t.Fatal(e)
	}
	if len(f.calls) != 0 {
		t.Fatal("incomplete batch was dispatched")
	}
	full := strings.Repeat(entry, 501)
	n, e := q.ImportJSONL(context.Background(), "batch-a", strings.NewReader(full))
	if e != nil || n != 501 {
		t.Fatalf("resume: %d %v", n, e)
	}
	if n, e = q.ImportJSONL(context.Background(), "batch-a", strings.NewReader(full)); e != nil || n != 501 {
		t.Fatal("same import was not idempotent", e)
	}
	if _, e = q.ImportJSONL(context.Background(), "batch-a", strings.NewReader(entry)); e == nil {
		t.Fatal("changed completed batch accepted")
	}
	if e = q.Run(context.Background(), f, 4, false); e != nil {
		t.Fatal(e)
	}
	c, e := q.Counts(context.Background())
	if e != nil || c.Succeeded != 501 || c.Queued != 0 || c.IncompleteBatches != 0 {
		t.Fatalf("counts: %+v %v", c, e)
	}
	if len(f.calls) != 501 {
		t.Fatalf("unique request IDs: %d", len(f.calls))
	}
	first, err := q.List(context.Background(), "succeeded", 0, 2)
	if err != nil || len(first) != 2 {
		t.Fatal("first page", err)
	}
	second, err := q.List(context.Background(), "succeeded", first[1].Sequence, 2)
	if err != nil || len(second) != 2 || second[0].Sequence <= first[1].Sequence {
		t.Fatal("cursor page", err)
	}
	for _, n := range f.calls {
		if n != 1 {
			t.Fatal("duplicate request")
		}
	}
}

func TestRetryUsesSameRequestAndReplaceRequiresGuard(t *testing.T) {
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	item := fixtureItem(t)
	item.Mode = "replace"
	if _, e = q.ImportJSONL(context.Background(), "bad", strings.NewReader(line(t, item))); e == nil {
		t.Fatal("unguarded replace queued")
	}
	item.Mode = "create"
	if _, e = q.ImportJSONL(context.Background(), "good", strings.NewReader(line(t, item))); e != nil {
		t.Fatal(e)
	}
	f := &fakeExecutor{offline: true}
	if e = q.Run(context.Background(), f, 1, false); e != nil {
		t.Fatal(e)
	}
	if _, e = q.db.Exec("UPDATE items SET next_attempt=0 WHERE batch_id='good'"); e != nil {
		t.Fatal(e)
	}
	if _, e = q.db.Exec("UPDATE routes SET not_before=0"); e != nil {
		t.Fatal(e)
	}
	f.offline = false
	if e = q.Run(context.Background(), f, 1, false); e != nil {
		t.Fatal(e)
	}
	if len(f.calls) != 1 {
		t.Fatal("retry changed request identity")
	}
	for _, n := range f.calls {
		if n != 2 {
			t.Fatal("expected retry")
		}
	}
}

type routeExecutor struct {
	mu    sync.Mutex
	calls map[string]int
}

func (f *routeExecutor) TransferUpload(_ context.Context, o client.TransferOptions) (protocol.Transfer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[o.DeviceID]++
	if o.DeviceID == "offline" {
		return protocol.Transfer{}, errors.New("DEVICE_OFFLINE")
	}
	return protocol.Transfer{State: "succeeded"}, nil
}
func (f *routeExecutor) TransferDownload(ctx context.Context, o client.TransferOptions) (protocol.Transfer, error) {
	return f.TransferUpload(ctx, o)
}

func TestOfflineRouteBacksOffWithoutDrainingItsBacklog(t *testing.T) {
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	a := fixtureItem(t)
	a.DeviceID = "offline"
	b := a
	b.DeviceID = "online"
	manifest := strings.Repeat(line(t, a), 1000) + line(t, b)
	if _, e = q.ImportJSONL(context.Background(), "routes", strings.NewReader(manifest)); e != nil {
		t.Fatal(e)
	}
	f := &routeExecutor{calls: map[string]int{}}
	if e = q.Run(context.Background(), f, 1, false); e != nil {
		t.Fatal(e)
	}
	if f.calls["offline"] != 1 || f.calls["online"] != 1 {
		t.Fatalf("offline queue was drained or other route starved: %v", f.calls)
	}
}

func TestInterruptedDispatcherRecoversStableRequest(t *testing.T) {
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	if _, e = q.ImportJSONL(context.Background(), "crash", strings.NewReader(line(t, fixtureItem(t)))); e != nil {
		t.Fatal(e)
	}
	page, e := q.List(context.Background(), "queued", 0, 1)
	if e != nil || len(page) != 1 {
		t.Fatal(e)
	}
	if _, e = q.db.Exec("UPDATE items SET state='running' WHERE seq=?", page[0].Sequence); e != nil {
		t.Fatal(e)
	}
	f := &fakeExecutor{}
	if e = q.Run(context.Background(), f, 1, false); e != nil {
		t.Fatal(e)
	}
	if f.calls[page[0].RequestID] != 1 {
		t.Fatal("interrupted request identity was not preserved")
	}
}

func TestMillionItemQueue(t *testing.T) {
	if os.Getenv("TENDRIL_MILLION_QUEUE_TEST") != "1" {
		t.Skip("explicit scalability exercise")
	}
	q, e := Open(filepath.Join(t.TempDir(), "queue.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer q.Close()
	entry := line(t, fixtureItem(t))
	r, w := io.Pipe()
	go func() {
		defer w.Close()
		for i := 0; i < 1_000_000; i++ {
			if _, e := io.WriteString(w, entry); e != nil {
				return
			}
		}
	}()
	n, e := q.ImportJSONL(context.Background(), "million", r)
	if e != nil || n != 1_000_000 {
		t.Fatalf("import %d: %v", n, e)
	}
	c, e := q.Counts(context.Background())
	if e != nil || c.Queued != 1_000_000 {
		t.Fatalf("counts %+v: %v", c, e)
	}
	seen := make(map[string]bool)
	for i := 0; i < 20; i++ {
		seq, route, requestID, _, err := q.claim(context.Background())
		if err != nil || seen[requestID] {
			t.Fatalf("claim %d: %v", i, err)
		}
		seen[requestID] = true
		if err = q.finish(context.Background(), seq, route, "succeeded", "", false); err != nil {
			t.Fatal(err)
		}
	}
	c, e = q.Counts(context.Background())
	if e != nil || c.Succeeded != 20 || c.Queued != 999_980 {
		t.Fatalf("after claims %+v: %v", c, e)
	}
}
