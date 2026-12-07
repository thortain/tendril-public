package endpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// Staged uploads land under <state-dir>/transfers/<id>.part with a small
// metadata file. The part file size is the authoritative resume offset; the
// metadata carries the immutable request and current state. A part file that
// appears without metadata is orphaned aside rather than reused, so a fresh
// request never mixes bytes from an unrelated interrupted run.

type transferMeta struct {
	Transfer protocol.Transfer `json:"transfer"`
}

func (r *runner) transferDir() string { return filepath.Join(r.config.StateDir, "transfers") }

func transferPart(dir, id string) string { return filepath.Join(dir, id+".part") }
func transferMetaPath(dir, id string) string {
	return filepath.Join(dir, id+".json")
}

func loadTransferMeta(dir, id string) (transferMeta, error) {
	var tm transferMeta
	b, e := os.ReadFile(transferMetaPath(dir, id))
	if e != nil {
		return tm, e
	}
	e = json.Unmarshal(b, &tm)
	return tm, e
}

func saveTransferMeta(dir string, tm transferMeta) error {
	b, e := json.Marshal(tm)
	if e != nil {
		return e
	}
	return atomicWrite(transferMetaPath(dir, tm.Transfer.ID), b, 0600)
}

func transferAck(t protocol.Transfer, errText string) protocol.Message {
	t.Updated = time.Now().UTC()
	t.Error = errText
	return protocol.Message{Kind: "transfer-ack", Transfer: &t}
}

func (r *runner) handleTransfer(m protocol.Message) (protocol.Message, error) {
	t := *m.Transfer
	dir := r.transferDir()
	if e := os.MkdirAll(dir, 0700); e != nil {
		return transferAck(t, e.Error()), nil
	}
	switch m.Kind {
	case "transfer-open":
		return r.transferOpen(dir, t)
	case "transfer-chunk":
		return r.transferChunk(dir, t, m.Data)
	case "transfer-read":
		return r.transferRead(dir, t)
	case "transfer-final":
		return r.transferFinal(dir, t)
	case "transfer-abort":
		return r.transferAbort(dir, t)
	default:
		return transferAck(t, "UNKNOWN_TRANSFER_STEP"), nil
	}
}

func (r *runner) transferOpen(dir string, t protocol.Transfer) (protocol.Message, error) {
	if e := t.Validate(); e != nil {
		return transferAck(t, e.Error()), nil
	}
	if !t.Expires.IsZero() && time.Now().UTC().After(t.Expires) {
		r.cleanupTransfer(dir, t.ID)
		return transferAck(t, "TRANSFER_EXPIRED"), nil
	}
	if t.Route != r.config.Route || t.Profile != r.config.Profile {
		return transferAck(t, "PERMISSION_DENIED"), nil
	}
	if !protocol.CapabilityAllowed(r.config.Capabilities, "transfer") {
		return transferAck(t, "PERMISSION_DENIED: capability transfer is not granted"), nil
	}
	now := time.Now().UTC()
	r.scheduleTransferReceiptPrune(dir, now)
	tm, e := loadTransferMeta(dir, t.ID)
	if e == nil {
		if tm.Transfer.Digest != t.Digest {
			return transferAck(t, "TRANSFER_STATE_CONFLICT: digest differs from staged transfer"), nil
		}
		if now.After(tm.Transfer.Expires) {
			os.Remove(transferPart(dir, t.ID))
			os.Remove(transferMetaPath(dir, t.ID))
			return transferAck(t, "TRANSFER_EXPIRED"), nil
		}
		if tm.Transfer.State == "succeeded" {
			return transferAck(tm.Transfer, ""), nil
		}
		if tm.Transfer.Direction == "download" {
			// Downloads pin size and content hash at open; progress is
			// client-pulled and tracked by the broker, so adoption returns
			// the pinned values unchanged.
			tm.Transfer.Updated = now
			if e = saveTransferMeta(dir, tm); e != nil {
				return transferAck(t, e.Error()), nil
			}
			return transferAck(tm.Transfer, ""), nil
		}
		if size, e := partSize(dir, t.ID); e == nil {
			tm.Transfer.Offset = size
		} else {
			return transferAck(t, e.Error()), nil
		}
		tm.Transfer.Updated = now
		if e = saveTransferMeta(dir, tm); e != nil {
			return transferAck(t, e.Error()), nil
		}
		return transferAck(tm.Transfer, ""), nil
	}
	if t.Direction == "download" {
		info, e := os.Stat(t.Path)
		if e != nil {
			return transferAck(t, "TRANSFER_SOURCE_MISSING: "+e.Error()), nil
		}
		if !info.Mode().IsRegular() {
			return transferAck(t, "TRANSFER_SOURCE_TYPE: source is not a regular file"), nil
		}
		sha, e := fileContentSHA256(t.Path)
		if e != nil {
			return transferAck(t, e.Error()), nil
		}
		// Size and content hash are pinned at open; finalization checks the
		// source has not changed underneath the transfer.
		t.Size = info.Size()
		t.SourceSHA256 = sha
		t.Offset = 0
		t.State = "staged"
		if t.Expires.IsZero() {
			t.Expires = now.Add(24 * time.Hour)
		}
		if t.Created.IsZero() {
			t.Created = now
		}
		t.Updated = now
		if e = saveTransferMeta(dir, transferMeta{Transfer: t}); e != nil {
			return transferAck(t, e.Error()), nil
		}
		return transferAck(t, ""), nil
	}
	if part, e := os.Stat(transferPart(dir, t.ID)); e == nil && part.Size() >= 0 {
		// Orphan part without metadata: move it aside, never reuse it.
		if e = os.Rename(transferPart(dir, t.ID), transferPart(dir, t.ID)+".orphan"); e != nil {
			return transferAck(t, e.Error()), nil
		}
	}
	f, e := os.OpenFile(transferPart(dir, t.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return transferAck(t, e.Error()), nil
	}
	if e = f.Close(); e != nil {
		return transferAck(t, e.Error()), nil
	}
	t.Offset = 0
	t.State = "staged"
	if t.Expires.IsZero() {
		t.Expires = now.Add(24 * time.Hour)
	}
	if t.Created.IsZero() {
		t.Created = now
	}
	t.Updated = now
	if err := saveTransferMeta(dir, transferMeta{Transfer: t}); err != nil {
		return transferAck(t, err.Error()), nil
	}
	return transferAck(t, ""), nil
}

func partSize(dir, id string) (int64, error) {
	info, e := os.Stat(transferPart(dir, id))
	if e != nil {
		return 0, e
	}
	return info.Size(), nil
}

func (r *runner) transferRead(dir string, t protocol.Transfer) (protocol.Message, error) {
	tm, e := loadTransferMeta(dir, t.ID)
	if e != nil {
		return transferAck(t, "TRANSFER_UNKNOWN: transfer not open"), nil
	}
	if tm.Transfer.Direction != "download" {
		return transferAck(t, "TRANSFER_STATE: not a download"), nil
	}
	// The requested offset comes from the message; the meta carries the
	// pinned size/hash, not the client's read cursor.
	want := t.Offset
	t = tm.Transfer
	if time.Now().UTC().After(t.Expires) {
		r.cleanupTransfer(dir, t.ID)
		t.State = "expired"
		return transferAck(t, "TRANSFER_EXPIRED: transfer discarded"), nil
	}
	if want < 0 || want > t.Size {
		return transferAck(t, fmt.Sprintf("TRANSFER_RANGE: offset %d of %d", want, t.Size)), nil
	}
	n := protocol.MaxChunkSize
	if t.Size-want < int64(n) {
		n = int(t.Size - want)
	}
	data := make([]byte, n)
	if n > 0 {
		f, e := os.Open(t.Path)
		if e != nil {
			return transferAck(t, "TRANSFER_SOURCE_MISSING: "+e.Error()), nil
		}
		rn, e := f.ReadAt(data, want)
		f.Close()
		if e != nil && e != io.EOF {
			return transferAck(t, e.Error()), nil
		}
		data = data[:rn]
	}
	t.Offset = want + int64(len(data))
	ack := transferAck(t, "")
	ack.Data = data
	return ack, nil
}

func (r *runner) transferChunk(dir string, t protocol.Transfer, data []byte) (protocol.Message, error) {
	if len(data) == 0 || len(data) > protocol.MaxChunkSize {
		return transferAck(t, "TRANSFER_CHUNK_RANGE: 1..64 KiB"), nil
	}
	tm, e := loadTransferMeta(dir, t.ID)
	if e != nil {
		return transferAck(t, "TRANSFER_UNKNOWN: staged transfer not open"), nil
	}
	if tm.Transfer.Direction == "download" {
		return transferAck(t, "TRANSFER_STATE: downloads serve bytes via transfer-read"), nil
	}
	if tm.Transfer.Digest != t.Digest {
		return transferAck(t, "TRANSFER_STATE_CONFLICT: digest differs"), nil
	}
	size, e := partSize(dir, t.ID)
	if e != nil {
		return transferAck(t, e.Error()), nil
	}
	if t.Offset < 0 || size < 0 || size > tm.Transfer.Size {
		return transferAck(t, "TRANSFER_RANGE: invalid staged size or offset"), nil
	}
	switch {
	case t.Offset < size:
		// Duplicate or replayed chunk: the staged bytes already cover it.
		tm.Transfer.Offset = size
		return transferAck(tm.Transfer, ""), nil
	case t.Offset != size:
		return transferAck(t, fmt.Sprintf("TRANSFER_GAP: staged %d, chunk at %d", size, t.Offset)), nil
	}
	if int64(len(data)) > tm.Transfer.Size-size {
		return transferAck(t, "TRANSFER_TOO_LARGE: staged bytes exceed declared size"), nil
	}
	f, e := os.OpenFile(transferPart(dir, t.ID), os.O_WRONLY, 0600)
	if e != nil {
		return transferAck(t, e.Error()), nil
	}
	if _, e = f.WriteAt(data, size); e != nil {
		f.Close()
		return transferAck(t, e.Error()), nil
	}
	if e = f.Close(); e != nil {
		return transferAck(t, e.Error()), nil
	}
	tm.Transfer.Offset = size + int64(len(data))
	tm.Transfer.Updated = time.Now().UTC()
	if e = saveTransferMeta(dir, tm); e != nil {
		return transferAck(t, e.Error()), nil
	}
	return transferAck(tm.Transfer, ""), nil
}

func (r *runner) transferFinal(dir string, t protocol.Transfer) (protocol.Message, error) {
	tm, e := loadTransferMeta(dir, t.ID)
	if e != nil {
		return transferAck(t, "TRANSFER_UNKNOWN: staged transfer not open"), nil
	}
	if tm.Transfer.Digest != t.Digest {
		return transferAck(t, "TRANSFER_STATE_CONFLICT: digest differs"), nil
	}
	t = tm.Transfer
	if time.Now().UTC().After(t.Expires) {
		r.cleanupTransfer(dir, t.ID)
		t.State = "expired"
		return transferAck(t, "TRANSFER_EXPIRED: staged bytes discarded"), nil
	}
	if t.State == "succeeded" {
		// Receipt replay describes the original placement. Never inspect or
		// overwrite a target that another actor may have changed since then.
		return transferAck(t, ""), nil
	}
	if t.Direction == "download" {
		// Serve-side verification: the source must not have changed while
		// the client pulled it.
		info, e := os.Stat(t.Path)
		if e != nil || !info.Mode().IsRegular() || info.Size() != t.Size {
			t.State = "failed"
			t.Error = "TRANSFER_CHANGED: source size changed during transfer"
			tm.Transfer = t
			saveTransferMeta(dir, tm)
			return transferAck(t, t.Error), nil
		}
		sha, e := fileContentSHA256(t.Path)
		if e != nil {
			return transferAck(t, e.Error()), nil
		}
		if sha != t.SourceSHA256 {
			t.State = "failed"
			t.Error = "TRANSFER_CHANGED: source content changed during transfer"
			tm.Transfer = t
			saveTransferMeta(dir, tm)
			return transferAck(t, t.Error), nil
		}
		return r.completeTransfer(dir, t)
	}
	if t.Offset != t.Size {
		return transferAck(t, fmt.Sprintf("TRANSFER_INCOMPLETE: staged %d of %d", t.Offset, t.Size)), nil
	}
	f, e := os.Open(transferPart(dir, t.ID))
	if e != nil {
		return transferAck(t, e.Error()), nil
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		f.Close()
		return transferAck(t, e.Error()), nil
	}
	// No Sync here: the hash is read-only and Windows rejects FlushFileBuffers
	// on a read handle. Each chunk writer flushed on close; power-loss
	// durability of the staged tail is explicitly not promised.
	f.Close()
	sum := hex.EncodeToString(h.Sum(nil)[:])
	if t.SourceSHA256 != "" && sum != t.SourceSHA256 {
		t.State = "failed"
		t.Error = "TRANSFER_HASH_MISMATCH: staged content does not match source sha256"
		tm.Transfer = t
		saveTransferMeta(dir, tm)
		return transferAck(t, t.Error), nil
	}
	if t.WriteMode == "replace" && t.ExpectedSHA256 != "" {
		cur, e := fileContentSHA256(t.Path)
		if e != nil {
			if os.IsNotExist(e) {
				return transferAck(t, "FILE_CONFLICT: expected content absent"), nil
			}
			return transferAck(t, e.Error()), nil
		}
		if cur != t.ExpectedSHA256 {
			return transferAck(t, fmt.Sprintf("FILE_CONFLICT: content changed (current sha256 %s)", cur)), nil
		}
	}
	if t.WriteMode == "create" {
		// Hard-link first: creation is exclusive and atomic, unlike a
		// exists-then-rename sequence.
		if e = os.Link(transferPart(dir, t.ID), t.Path); e != nil {
			if os.IsExist(e) {
				return transferAck(t, "FILE_CONFLICT: create target exists"), nil
			}
			if isCrossDevice(e) {
				// Staged part and target live on different volumes (a
				// secondary drive, Android shared storage): stream-copy to a
				// temporary file beside the target, then place it there.
				return r.finalizeCopy(dir, t, tm, sum, true)
			}
			return transferAck(t, e.Error()), nil
		}
	} else {
		if e = os.Rename(transferPart(dir, t.ID), t.Path); e != nil {
			if isCrossDevice(e) {
				return r.finalizeCopy(dir, t, tm, sum, false)
			}
			return transferAck(t, e.Error()), nil
		}
	}
	if e = syncDirectory(filepath.Dir(t.Path)); e != nil {
		// The target is already placed. Record that fact even when directory
		// syncing is unavailable, so a retry cannot repeat the placement.
		t.SourceSHA256 = sum
		return r.completeTransfer(dir, t)
	}
	t.SourceSHA256 = sum
	return r.completeTransfer(dir, t)
}

// finalizeCopy places staged bytes on a volume that cannot link or rename to
// the target. The copy lands in a temporary file beside the target and is
// then moved the final (same-volume) step. This placement is explicitly not
// atomic: peak disk usage doubles for the file, a create-conflict check races
// (TOCTOU), and a crash mid-copy leaves a .tendril-copy-* temporary rather
// than a half-written target.
func (r *runner) finalizeCopy(dir string, t protocol.Transfer, tm transferMeta, sum string, exclusive bool) (protocol.Message, error) {
	tmp := t.Path + ".tendril-copy-" + t.ID
	src, e := os.Open(transferPart(dir, t.ID))
	if e != nil {
		return transferAck(t, e.Error()), nil
	}
	dst, e := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		src.Close()
		return transferAck(t, e.Error()), nil
	}
	if _, e = io.Copy(dst, src); e != nil {
		src.Close()
		dst.Close()
		os.Remove(tmp)
		return transferAck(t, e.Error()), nil
	}
	if e = dst.Sync(); e != nil {
		src.Close()
		dst.Close()
		os.Remove(tmp)
		return transferAck(t, e.Error()), nil
	}
	if e = dst.Close(); e != nil {
		src.Close()
		os.Remove(tmp)
		return transferAck(t, e.Error()), nil
	}
	src.Close()
	if exclusive {
		if _, e = os.Stat(t.Path); e == nil {
			os.Remove(tmp)
			return transferAck(t, "FILE_CONFLICT: create target exists"), nil
		}
	}
	if e = atomicRename(tmp, t.Path); e != nil {
		os.Remove(tmp)
		return transferAck(t, e.Error()), nil
	}
	t.SourceSHA256 = sum
	// The non-atomic nature of this placement is a documented contract
	// property, not a per-transfer error string.
	return r.completeTransfer(dir, t)
}

// Keep the durable receipt until the original expiry. Losing a final reply
// must not turn a completed placement into an unknown or repeated mutation.
func (r *runner) completeTransfer(dir string, t protocol.Transfer) (protocol.Message, error) {
	t.State, t.Error = "succeeded", ""
	t.Offset = t.Size
	t.Updated = time.Now().UTC()
	if e := saveTransferMeta(dir, transferMeta{Transfer: t}); e != nil {
		return transferAck(t, "TRANSFER_RECEIPT_WRITE_FAILED: placement may have completed: "+e.Error()), nil
	}
	// The payload can be reclaimed independently of its completion evidence.
	// A failed unlink is retried by expiry cleanup; the receipt stays intact.
	os.Remove(transferPart(dir, t.ID))
	return transferAck(t, ""), nil
}

// The broker sends expiry aborts when connected. A bounded-memory background
// sweep handles missed aborts without rescanning all history for every file.
func (r *runner) scheduleTransferReceiptPrune(dir string, now time.Time) {
	if now.UnixNano() < r.transferPruneNext.Load() || !r.transferPruning.CompareAndSwap(false, true) {
		return
	}
	r.transferPruneNext.Store(now.Add(time.Hour).UnixNano())
	go func() { defer r.transferPruning.Store(false); r.pruneTransferReceipts(dir, now) }()
}

func (r *runner) pruneTransferReceipts(dir string, now time.Time) {
	f, e := os.Open(dir)
	if e != nil {
		return
	}
	defer f.Close()
	for {
		entries, readErr := f.ReadDir(256)
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			id := entry.Name()[:len(entry.Name())-len(".json")]
			tm, e := loadTransferMeta(dir, id)
			if e == nil && tm.Transfer.ID == id && tm.Transfer.State == "succeeded" && !tm.Transfer.Expires.IsZero() && now.After(tm.Transfer.Expires) {
				r.cleanupTransfer(dir, id)
			}
		}
		if readErr != nil {
			return
		}
	}
}

func (r *runner) transferAbort(dir string, t protocol.Transfer) (protocol.Message, error) {
	r.cleanupTransfer(dir, t.ID)
	t.State = "aborted"
	return transferAck(t, ""), nil
}

func (r *runner) cleanupTransfer(dir, id string) {
	os.Remove(transferPart(dir, id))
	os.Remove(transferMetaPath(dir, id))
}
