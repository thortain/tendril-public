package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

// After a hard broker restart the persisted staged offset can sit BEHIND the
// bytes the endpoint already accepted (acknowledged offsets are flushed to
// SQLite lazily). The endpoint dedupes the replayed window and its ack jumps
// to the true staged size; the client must realign its read cursor with that
// authority. Without realignment the replayed bytes are written at the wrong
// offsets and the staged file fails the final hash check - the transfer can
// never complete.
func TestTransferUploadReplayRealignsReadCursor(t *testing.T) {
	size := 131072 + 4096 // two full chunks plus a tail
	src := make([]byte, size)
	for i := range src {
		src[i] = byte(i * 7 % 251)
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "src.bin")
	if e := os.WriteFile(srcPath, src, 0o600); e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(src)
	// The endpoint already staged this many bytes before the broker died.
	staged := int64(131072)
	assembled := make([]byte, size)
	// The endpoint's pre-staged window already holds these bytes on its side.
	copy(assembled[:staged], src[:staged])
	written := map[int64]bool{}
	mismatch := make(chan string, 4)

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(protocol.Transfer{
			ID: "t1", RequestID: "rid", State: "staged", Size: int64(size), Offset: 0,
			SourceSHA256: hex.EncodeToString(h[:]), Direction: "upload",
		})
	})
	mux.HandleFunc("/v1/transfers/t1/chunk", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Offset int64  `json:"offset"`
			Data   []byte `json:"data"`
		}
		if e := json.NewDecoder(r.Body).Decode(&body); e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		off := body.Offset
		// Replay window: the endpoint already has these bytes, so it answers
		// with its true staged size and writes nothing (idempotent dedupe).
		if off < staged {
			json.NewEncoder(w).Encode(protocol.Transfer{ID: "t1", State: "staged", Size: int64(size), Offset: staged})
			return
		}
		if off+int64(len(body.Data)) > int64(size) {
			mismatch <- fmt.Sprintf("chunk past declared size at %d", off)
			http.Error(w, "past size", 409)
			return
		}
		want := src[off : off+int64(len(body.Data))]
		if string(want) != string(body.Data) {
			mismatch <- fmt.Sprintf("wrong bytes at %d (want source bytes there)", off)
			http.Error(w, "content mismatch", 409)
			return
		}
		copy(assembled[off:], body.Data)
		written[off] = true
		json.NewEncoder(w).Encode(protocol.Transfer{ID: "t1", State: "staged", Size: int64(size), Offset: off + int64(len(body.Data))})
	})
	mux.HandleFunc("/v1/transfers/t1/final", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256(assembled)
		if hex.EncodeToString(sum[:]) != hex.EncodeToString(h[:]) {
			json.NewEncoder(w).Encode(protocol.Transfer{ID: "t1", State: "failed", Size: int64(size), Offset: staged, Error: "TRANSFER_HASH_MISMATCH: staged content does not match source sha256"})
			return
		}
		json.NewEncoder(w).Encode(protocol.Transfer{ID: "t1", State: "succeeded", Size: int64(size), Offset: int64(size)})
	})
	s := httptest.NewServer(mux)
	defer s.Close()

	c := &Client{URL: s.URL, HTTP: s.Client(), Token: "t"}
	tr, e := c.TransferUpload(context.Background(), TransferOptions{RequestID: "rid", DeviceID: "d", Route: "lab", Profile: "operator", LocalPath: srcPath, RemotePath: "/tmp/x"})
	if e != nil {
		t.Fatalf("resume over a replay window failed: %v", e)
	}
	if tr.State != "succeeded" {
		t.Fatalf("state %s: %s", tr.State, tr.Error)
	}
	select {
	case m := <-mismatch:
		t.Fatalf("upload wrote %s", m)
	default:
	}
	if string(assembled) != string(src) {
		t.Fatal("assembled transfer bytes differ from the source")
	}
}
