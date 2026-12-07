package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestDownloadExclusivePlacementAndCompletedRecovery(t *testing.T) {
	for _, interrupt := range []string{"target-appears", "final-reply-lost"} {
		t.Run(interrupt, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "download.bin")
			payload := []byte("verified downloaded bytes")
			sum := sha256.Sum256(payload)
			tr := protocol.Transfer{ID: "download", RequestID: "original-request", Direction: "download", State: "staged", Size: int64(len(payload)), SourceSHA256: hex.EncodeToString(sum[:])}
			var finalized atomic.Bool
			var reads, finals atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/transfers":
					v := tr
					if finalized.Load() {
						v.State = "succeeded"
					}
					json.NewEncoder(w).Encode(v)
				case "/v1/transfers/download/data":
					reads.Add(1)
					w.Write(payload)
				case "/v1/transfers/download/final":
					finals.Add(1)
					finalized.Store(true)
					if interrupt == "final-reply-lost" {
						http.Error(w, "connection lost after commit", 502)
						return
					}
					if e := os.WriteFile(target, []byte("independent newer file"), 0600); e != nil {
						t.Error(e)
					}
					v := tr
					v.State = "succeeded"
					json.NewEncoder(w).Encode(v)
				default:
					http.NotFound(w, r)
				}
			}))
			defer s.Close()
			c := &Client{URL: s.URL, HTTP: s.Client()}
			o := TransferOptions{DeviceID: "device", Route: "native", Profile: "operator", RequestID: tr.RequestID, LocalPath: target, RemotePath: "/source.bin"}
			if _, e := c.TransferDownload(context.Background(), o); e == nil {
				t.Fatal("expected interrupted placement")
			} else if interrupt == "target-appears" && !strings.Contains(e.Error(), "TRANSFER_TARGET_EXISTS") {
				t.Fatalf("unexpected conflict: %v", e)
			}
			if b, e := os.ReadFile(target + ".tendril-part"); e != nil || string(b) != string(payload) {
				t.Fatalf("verified partial not preserved: %q %v", b, e)
			}
			if interrupt == "target-appears" {
				if b, _ := os.ReadFile(target); string(b) != "independent newer file" {
					t.Fatal("download overwrote the concurrent local edit")
				}
				if e := os.Remove(target); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := c.TransferDownload(context.Background(), o); e != nil {
				t.Fatalf("completed-transfer local recovery failed: %v", e)
			}
			if b, _ := os.ReadFile(target); string(b) != string(payload) {
				t.Fatal("recovered destination differs")
			}
			if _, e := c.TransferDownload(context.Background(), o); e != nil {
				t.Fatalf("completed result not idempotent: %v", e)
			}
			if reads.Load() != 1 || finals.Load() != 1 {
				t.Fatalf("recovery repeated transfer: reads=%d finals=%d", reads.Load(), finals.Load())
			}
			if e := os.WriteFile(target, []byte("newer edit after completion"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e := c.TransferDownload(context.Background(), o); e == nil || !strings.Contains(e.Error(), "TRANSFER_TARGET_EXISTS") {
				t.Fatalf("completed retry did not preserve later edit: %v", e)
			}
		})
	}
}

func TestDownloadVerifiesPartialBeforeFinalizing(t *testing.T) {
	target := filepath.Join(t.TempDir(), "download.bin")
	if e := os.WriteFile(target+".tendril-part", []byte("bad"), 0600); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256([]byte("good"))
	tr := protocol.Transfer{ID: "download", State: "staged", Size: 3, SourceSHA256: hex.EncodeToString(sum[:])}
	var finalCalled atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/transfers" {
			json.NewEncoder(w).Encode(tr)
		} else {
			finalCalled.Store(true)
			http.Error(w, "must verify local bytes first", 500)
		}
	}))
	defer s.Close()
	c := &Client{URL: s.URL, HTTP: s.Client()}
	_, e := c.TransferDownload(context.Background(), TransferOptions{DeviceID: "device", Route: "native", Profile: "operator", RequestID: "original", LocalPath: target, RemotePath: "/source.bin"})
	if e == nil || !strings.Contains(e.Error(), "TRANSFER_HASH_MISMATCH") || finalCalled.Load() {
		t.Fatalf("damaged partial was finalized: %v called=%v", e, finalCalled.Load())
	}
}

func TestUploadReplaysCompletedReceipt(t *testing.T) {
	local := filepath.Join(t.TempDir(), "upload.bin")
	if e := os.WriteFile(local, []byte("payload"), 0600); e != nil {
		t.Fatal(e)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/transfers" {
			t.Errorf("completed upload was replayed: %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(protocol.Transfer{ID: "upload", RequestID: "original", State: "succeeded"})
	}))
	defer s.Close()
	c := &Client{URL: s.URL, HTTP: s.Client()}
	got, e := c.TransferUpload(context.Background(), TransferOptions{DeviceID: "device", Route: "native", Profile: "operator", RequestID: "original", LocalPath: local, RemotePath: "/target.bin"})
	if e != nil || got.ID != "upload" || got.State != "succeeded" {
		t.Fatalf("completed upload recovery: %+v %v", got, e)
	}
}
