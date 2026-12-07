package endpoint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

func transferRunner(t *testing.T, caps []string) (*runner, string) {
	t.Helper()
	dir := t.TempDir()
	r := &runner{config: protocol.Config{StateDir: dir, Route: "native", Profile: "operator", Capabilities: caps}}
	return r, filepath.Join(dir, "target.bin")
}

func newTransfer(id, target string) protocol.Transfer {
	tr := protocol.Transfer{ID: id, RequestID: "req-" + id, DeviceID: "dev", Route: "native", Profile: "operator", Direction: "upload", Path: target, WriteMode: "create", Size: 0, State: "staged", Expires: time.Now().UTC().Add(time.Hour)}
	return tr
}

func step(t *testing.T, r *runner, kind string, tr protocol.Transfer, data []byte) protocol.Transfer {
	t.Helper()
	ack, e := r.handleTransfer(protocol.Message{Kind: kind, Transfer: &tr, Data: data})
	if e != nil {
		t.Fatalf("%s transport error: %v", kind, e)
	}
	if ack.Kind != "transfer-ack" || ack.Transfer == nil {
		t.Fatalf("bad ack: %+v", ack)
	}
	return *ack.Transfer
}

func TestTransferUploadResumesAcrossRestartAndVerifiesHash(t *testing.T) {
	r, target := transferRunner(t, []string{"transfer"})
	tr := newTransfer("up-1", target)
	full := bytes.Repeat([]byte("abcdefgh"), 9000) // 72,000 bytes: multi-chunk
	sum := sha256.Sum256(full)
	tr.Size = int64(len(full))
	tr.Digest = protocol.Digest(tr)
	tr.SourceSHA256 = hex.EncodeToString(sum[:])

	got := step(t, r, "transfer-open", tr, nil)
	if got.Error != "" || got.Offset != 0 || got.State != "staged" {
		t.Fatalf("open: %+v", got)
	}
	// One full 64 KiB chunk before the simulated connection drop.
	chunk := tr
	chunk.Offset = 0
	got = step(t, r, "transfer-chunk", chunk, full[0:protocol.MaxChunkSize])
	if got.Error != "" {
		t.Fatalf("first chunk: %s", got.Error)
	}
	if got.Offset != protocol.MaxChunkSize {
		t.Fatalf("staged offset: %d", got.Offset)
	}

	// Endpoint restart: a fresh runner adopts the staged offset by digest.
	r2, _ := transferRunnerAdopt(t, r)
	got = step(t, r2, "transfer-open", tr, nil)
	if got.Error != "" || got.Offset != protocol.MaxChunkSize {
		t.Fatalf("resume after restart: %+v", got)
	}
	// Replayed chunk is idempotent.
	replay := tr
	replay.Offset = 0
	got = step(t, r2, "transfer-chunk", replay, full[0:protocol.MaxChunkSize])
	if got.Error != "" || got.Offset != protocol.MaxChunkSize {
		t.Fatalf("replay handling: %+v", got)
	}
	// Gap is explicit.
	gap := tr
	gap.Offset = got.Offset + 10
	got = step(t, r2, "transfer-chunk", gap, full[got.Offset+10:got.Offset+20])
	if !strings.HasPrefix(got.Error, "TRANSFER_GAP") {
		t.Fatalf("gap error: %q", got.Error)
	}
	for off := protocol.MaxChunkSize; off < len(full); off += protocol.MaxChunkSize {
		end := off + protocol.MaxChunkSize
		if end > len(full) {
			end = len(full)
		}
		chunk := tr
		chunk.Offset = int64(off)
		got = step(t, r2, "transfer-chunk", chunk, full[off:end])
		if got.Error != "" {
			t.Fatalf("chunk at %d: %s", off, got.Error)
		}
	}
	got = step(t, r2, "transfer-final", tr, nil)
	if got.Error != "" || got.State != "succeeded" {
		t.Fatalf("final: %+v", got)
	}
	b, e := os.ReadFile(target)
	if e != nil || !bytes.Equal(b, full) {
		t.Fatalf("target bytes: %v len=%d", e, len(b))
	}
	// Payload staging is released, but completion evidence survives a lost
	// final acknowledgement and endpoint restart until the original expiry.
	if _, e := os.Stat(transferPart(r2.transferDir(), tr.ID)); !os.IsNotExist(e) {
		t.Fatalf("staged payload remains: %v", e)
	}
	if tm, e := loadTransferMeta(r2.transferDir(), tr.ID); e != nil || tm.Transfer.State != "succeeded" {
		t.Fatalf("completion receipt missing: %+v %v", tm, e)
	}
	if e := os.WriteFile(target, []byte("later independent edit"), 0600); e != nil {
		t.Fatal(e)
	}
	r3, _ := transferRunnerAdopt(t, r2)
	for _, kind := range []string{"transfer-final", "transfer-open"} {
		got = step(t, r3, kind, tr, nil)
		if got.Error != "" || got.State != "succeeded" || got.Offset != tr.Size || got.SourceSHA256 != tr.SourceSHA256 {
			t.Fatalf("lost acknowledgement recovery (%s): %+v", kind, got)
		}
	}
	if b, _ := os.ReadFile(target); string(b) != "later independent edit" {
		t.Fatal("receipt replay changed the target")
	}
	wrong := tr
	wrong.Digest = "different request"
	if got = step(t, r3, "transfer-final", wrong, nil); !strings.HasPrefix(got.Error, "TRANSFER_STATE_CONFLICT") {
		t.Fatalf("receipt replay accepted a different digest: %+v", got)
	}
}

// transferRunnerAdopt builds a second runner over the same state directory,
// simulating an endpoint process restart.
func transferRunnerAdopt(t *testing.T, r *runner) (*runner, string) {
	t.Helper()
	r2 := &runner{config: r.config}
	return r2, filepath.Join(r.config.StateDir, "target.bin")
}

func TestTransferFailuresKeepStagedRetryable(t *testing.T) {
	r, target := transferRunner(t, []string{"transfer"})
	tr := newTransfer("up-2", target)
	payload := []byte("first half-second half")
	tr.Size = int64(len(payload))
	tr.Digest = protocol.Digest(tr)
	tr.SourceSHA256 = func() string { s := sha256.Sum256(payload); return hex.EncodeToString(s[:]) }()
	if got := step(t, r, "transfer-open", tr, nil); got.Error != "" {
		t.Fatal(got.Error)
	}
	c1 := tr
	c1.Offset = 0
	step(t, r, "transfer-chunk", c1, payload[:10])
	c2 := tr
	c2.Offset = 10
	if got := step(t, r, "transfer-chunk", c2, payload[10:17]); got.Error != "" { // deliberately short
		t.Fatal(got.Error)
	}
	got := step(t, r, "transfer-final", tr, nil)
	if !strings.HasPrefix(got.Error, "TRANSFER_INCOMPLETE") {
		t.Fatalf("incomplete final: %q", got.Error)
	}
	if _, e := os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("incomplete final placed a target")
	}
	// Over-long declared size check.
	big := newTransfer("up-3", filepath.Join(r.config.StateDir, "other.bin"))
	big.Size = 1
	big.Digest = protocol.Digest(big)
	step(t, r, "transfer-open", big, nil)
	ch := big
	ch.Offset = 0
	if got = step(t, r, "transfer-chunk", ch, make([]byte, 5)); !strings.HasPrefix(got.Error, "TRANSFER_TOO_LARGE") {
		t.Fatalf("oversize chunk: %q", got.Error)
	}
	// Abort releases staging.
	if got = step(t, r, "transfer-abort", big, nil); got.State != "aborted" {
		t.Fatalf("abort: %+v", got)
	}
	if _, e := os.Stat(filepath.Join(r.config.StateDir, "transfers", "up-3.part")); !os.IsNotExist(e) {
		t.Fatal("abort left staging")
	}
}

func TestTransferCreateConflictAndCapability(t *testing.T) {
	r, target := transferRunner(t, []string{"exec"}) // no transfer capability
	tr := newTransfer("up-4", target)
	tr.Digest = protocol.Digest(tr)
	got := step(t, r, "transfer-open", tr, nil)
	if !strings.HasPrefix(got.Error, "PERMISSION_DENIED") {
		t.Fatalf("capability enforcement: %q", got.Error)
	}
	r2, target2 := transferRunner(t, []string{"transfer"})
	_ = os.WriteFile(target2, []byte("existing"), 0600)
	tr2 := newTransfer("up-5", target2)
	tr2.Size = 2
	tr2.Digest = protocol.Digest(tr2)
	step(t, r2, "transfer-open", tr2, nil)
	ch := tr2
	ch.Offset = 0
	step(t, r2, "transfer-chunk", ch, []byte("xy"))
	got = step(t, r2, "transfer-final", tr2, nil)
	if got.Error != "FILE_CONFLICT: create target exists" {
		t.Fatalf("create conflict: %q", got.Error)
	}
	if b, _ := os.ReadFile(target2); string(b) != "existing" {
		t.Fatal("create conflict touched the target")
	}
}

func TestDownloadPinsServesAndDetectsSourceChange(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.bin")
	payload := bytes.Repeat([]byte("xyzw"), 20000) // 80,000 bytes
	if e := os.WriteFile(src, payload, 0600); e != nil {
		t.Fatal(e)
	}
	r, _ := transferRunner(t, []string{"transfer"})
	tr := protocol.Transfer{ID: "dl-1", RequestID: "req-dl", DeviceID: "dev", Route: "native", Profile: "operator", Direction: "download", Path: src}
	tr.Digest = protocol.Digest(tr)
	got := step(t, r, "transfer-open", tr, nil)
	sum := sha256.Sum256(payload)
	if got.Error != "" || got.Size != int64(len(payload)) || got.SourceSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("download open pinned wrong: %+v", got)
	}
	// Reopen after restart keeps the pinned size/hash.
	r2, _ := transferRunnerAdopt(t, r)
	got = step(t, r2, "transfer-open", tr, nil)
	if got.Error != "" || got.SourceSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("download reopen: %+v", got)
	}
	var pulled []byte
	for off := int64(0); off < got.Size; off += protocol.MaxChunkSize {
		rd := tr
		rd.Offset = off
		ack, e := r2.handleTransfer(protocol.Message{Kind: "transfer-read", Transfer: &rd})
		if e != nil || len(ack.Data) == 0 {
			t.Fatalf("read at %d: %v", off, e)
		}
		pulled = append(pulled, ack.Data...)
	}
	if !bytes.Equal(pulled, payload) {
		t.Fatalf("served bytes differ from source: pulled %d of %d", len(pulled), len(payload))
	}
	got = step(t, r2, "transfer-final", tr, nil)
	if got.State != "succeeded" {
		t.Fatalf("download final: %+v", got)
	}
	// Source changed mid-transfer is detected at finalization.
	tr2 := protocol.Transfer{ID: "dl-2", Expires: time.Now().UTC().Add(time.Hour), RequestID: "req-dl2", DeviceID: "dev", Route: "native", Profile: "operator", Direction: "download", Path: src}
	tr2.Digest = protocol.Digest(tr2)
	got = step(t, r2, "transfer-open", tr2, nil)
	if got.Error != "" {
		t.Fatal(got.Error)
	}
	if e := os.WriteFile(src, append(payload, '!'), 0600); e != nil {
		t.Fatal(e)
	}
	if replay := step(t, r2, "transfer-final", tr, nil); replay.State != "succeeded" || replay.Error != "" || replay.SourceSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("download completion receipt was not replayed: %+v", replay)
	}
	got = step(t, r2, "transfer-final", tr2, nil)
	if !strings.HasPrefix(got.Error, "TRANSFER_CHANGED") {
		t.Fatalf("source change detection: %+v", got)
	}
	// Reading beyond the pinned size is explicit.
	rd := tr2
	rd.Offset = got.Size + 1
	if got = step(t, r2, "transfer-read", rd, nil); !strings.HasPrefix(got.Error, "TRANSFER_RANGE") {
		t.Fatalf("range error: %q", got.Error)
	}
}

func TestTransferExpiryDiscardsStaging(t *testing.T) {
	r, target := transferRunner(t, []string{"transfer"})
	tr := newTransfer("up-6", target)
	tr.Digest = protocol.Digest(tr)
	tr.Expires = time.Now().UTC().Add(-time.Minute)
	got := step(t, r, "transfer-open", tr, nil)
	if !strings.HasPrefix(got.Error, "TRANSFER_EXPIRED") {
		t.Fatalf("expired reopen: %q", got.Error)
	}
}

func TestTransferReceiptExpiryLeavesActiveStagingAndTargets(t *testing.T) {
	r, target := transferRunner(t, []string{"transfer"})
	tr := newTransfer("receipt-expiry", target)
	tr = step(t, r, "transfer-open", tr, nil)
	tr = step(t, r, "transfer-final", tr, nil)
	if tr.State != "succeeded" || tr.Error != "" {
		t.Fatalf("completion: %+v", tr)
	}
	tr.Expires = time.Now().Add(-time.Minute)
	if e := saveTransferMeta(r.transferDir(), transferMeta{Transfer: tr}); e != nil {
		t.Fatal(e)
	}
	active := newTransfer("still-staged", filepath.Join(r.config.StateDir, "active.bin"))
	if got := step(t, r, "transfer-open", active, nil); got.Error != "" {
		t.Fatal(got.Error)
	}
	// Receipt pruning is asynchronous and rate-limited; exercise one complete
	// sweep explicitly instead of requiring transfer-open to block on history.
	r.pruneTransferReceipts(r.transferDir(), time.Now())
	if _, e := os.Stat(transferMetaPath(r.transferDir(), tr.ID)); !os.IsNotExist(e) {
		t.Fatalf("expired receipt remains: %v", e)
	}
	if _, e := os.Stat(target); e != nil {
		t.Fatalf("receipt cleanup removed final target: %v", e)
	}
	if _, e := os.Stat(transferPart(r.transferDir(), active.ID)); e != nil {
		t.Fatalf("receipt cleanup removed active staging: %v", e)
	}
}

func TestReceiptPruningIsRateLimitedAndAsynchronous(t *testing.T) {
	r, _ := transferRunner(t, []string{"transfer"})
	dir := r.transferDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	tr := newTransfer("expired-background", filepath.Join(r.config.StateDir, "fixture"))
	tr.State = "succeeded"
	tr.Expires = time.Now().Add(-time.Hour)
	if err := saveTransferMeta(dir, transferMeta{Transfer: tr}); err != nil {
		t.Fatal(err)
	}
	r.transferPruneNext.Store(time.Now().Add(time.Hour).UnixNano())
	r.scheduleTransferReceiptPrune(dir, time.Now())
	if _, err := os.Stat(transferMetaPath(dir, tr.ID)); err != nil {
		t.Fatal("rate-limited sweep ran", err)
	}
	r.transferPruneNext.Store(0)
	r.scheduleTransferReceiptPrune(dir, time.Now())
	deadline := time.Now().Add(3 * time.Second)
	for r.transferPruning.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r.transferPruning.Load() {
		t.Fatal("background sweep did not finish")
	}
	if _, err := os.Stat(transferMetaPath(dir, tr.ID)); !os.IsNotExist(err) {
		t.Fatal("expired receipt not pruned", err)
	}
}

func TestFinalizeCopyFallback(t *testing.T) {
	r, target := transferRunner(t, []string{"transfer"})
	dir := r.transferDir()
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	body := []byte("staged payload for copy placement")
	if e := os.WriteFile(filepath.Join(dir, "cp-1.part"), body, 0600); e != nil {
		t.Fatal(e)
	}
	tr := newTransfer("cp-1", target)
	tr.Size = int64(len(body))
	tr.Digest = protocol.Digest(tr)
	tm := transferMeta{Transfer: tr}
	sum := sha256.Sum256(body)
	ack, e := r.finalizeCopy(dir, tr, tm, hex.EncodeToString(sum[:]), true)
	if e != nil || ack.Transfer.State != "succeeded" || ack.Transfer.Error != "" {
		t.Fatalf("copy placement failed: %+v %v", ack, e)
	}
	if b, e := os.ReadFile(target); e != nil || !bytes.Equal(b, body) {
		t.Fatalf("target bytes wrong: %v", e)
	}
	if _, e := os.Stat(filepath.Join(dir, "cp-1.part")); !os.IsNotExist(e) {
		t.Fatal("copy fallback left the staged part")
	}
	// Create exclusivity still rejects an existing target and leaves it alone.
	tr2 := newTransfer("cp-2", target)
	tm2 := transferMeta{Transfer: tr2}
	if e = os.WriteFile(filepath.Join(dir, "cp-2.part"), []byte("second"), 0600); e != nil {
		t.Fatal(e)
	}
	ack, _ = r.finalizeCopy(dir, tr2, tm2, "", true)
	if !strings.HasPrefix(ack.Transfer.Error, "FILE_CONFLICT") {
		t.Fatalf("copy create conflict: %q", ack.Transfer.Error)
	}
	if b, _ := os.ReadFile(target); !bytes.Equal(b, body) {
		t.Fatal("copy create conflict changed the target")
	}
	entries, _ := os.ReadDir(filepath.Dir(target))
	for _, en := range entries {
		if strings.Contains(en.Name(), ".tendril-copy-") {
			t.Fatalf("copy fallback leaked temporaries: %s", en.Name())
		}
	}
	// Replace mode overwrites the existing target.
	tr3 := newTransfer("cp-3", target)
	tm3 := transferMeta{Transfer: tr3}
	if e = os.WriteFile(filepath.Join(dir, "cp-3.part"), []byte("third"), 0600); e != nil {
		t.Fatal(e)
	}
	ack, _ = r.finalizeCopy(dir, tr3, tm3, "", false)
	if ack.Transfer.Error != "" || ack.Transfer.State != "succeeded" {
		t.Fatalf("copy replace failed: %+v", *ack.Transfer)
	}
	if b, _ := os.ReadFile(target); string(b) != "third" {
		t.Fatal("copy replace did not overwrite")
	}
}
