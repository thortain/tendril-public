package autoupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"github.com/thortain/tendril-public/internal/update"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSignedFeedRejectsChangedPayloadAndRedirect(t *testing.T) {
	dir := t.TempDir()
	pub, key, _ := update.GenerateKey()
	keyPath := filepath.Join(dir, "public")
	if e := update.SaveKeyFile(keyPath, pub, 0600); e != nil {
		t.Fatal(e)
	}
	original := []byte("signed bytes")
	hash := sha256.Sum256(original)
	m := update.Manifest{Component: "tendril-endpoint", SourceCommit: strings.Repeat("a", 40), Version: "0.2.0", Built: time.Now(), Expires: time.Now().Add(time.Hour), Artifacts: []update.Artifact{{OS: runtime.GOOS, Arch: runtime.GOARCH, File: "endpoint", SHA256: hex.EncodeToString(hash[:]), Size: int64(len(original))}}}
	envelope, _ := update.Sign(key, m)
	body, _ := json.Marshal(envelope)
	endpointReads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/release.json":
			w.Write(body)
		case "/endpoint":
			endpointReads++
			w.Write([]byte("changed bytes"))
		default:
			http.Redirect(w, r, "/endpoint", 302)
		}
	}))
	defer server.Close()
	c := Config{StateDir: dir, PublicKey: keyPath, Feed: server.URL + "/release.json"}
	var progress []protocol.UpdateProgress
	if _, _, e := c.stageProgress(context.Background(), buildinfo.Info{Version: "0.1.0"}, func(p protocol.UpdateProgress) { progress = append(progress, p) }); e == nil || !strings.Contains(e.Error(), "MISMATCH") {
		t.Fatalf("changed binary accepted: %v", e)
	}
	if len(progress) < 2 || progress[0].Stage != "downloading" || progress[len(progress)-1].Stage != "verifying" {
		t.Fatal("missing observed download and verification phases")
	}
	for _, p := range progress {
		if p.BytesDone > p.BytesTotal || (p.Stage != "downloading" && p.Stage != "verifying") {
			t.Fatal("invalid artifact reported installation progress")
		}
	}
	if endpointReads != 1 {
		t.Fatal("did not fetch the actual signed artifact")
	}
	if _, e := c.open(context.Background(), server.URL+"/redirect"); e == nil {
		t.Fatal("redirect accepted")
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "candidate-") {
			t.Fatal("rejected candidate retained")
		}
	}
}
func TestInterruptedUpdateRestoresOnlyRecordedBackup(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "agent")
	c := Config{StateDir: dir, Binary: binary}
	if e := os.WriteFile(binary, []byte("broken candidate"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(c.backupPath(), []byte("prior verified binary"), 0700); e != nil {
		t.Fatal(e)
	}
	hash, _ := digest(c.backupPath())
	candidate := strings.Repeat("b", 64)
	if e := writeJSON(c.pendingPath(), transaction{PriorSHA: hash, CandidateSHA: candidate}); e != nil {
		t.Fatal(e)
	}
	if e := c.recover(); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(binary)
	if string(b) != "prior verified binary" {
		t.Fatal("previous bytes not restored")
	}
	rejected, _ := os.ReadFile(filepath.Join(dir, "rejected.sha256"))
	if string(rejected) != candidate {
		t.Fatal("failed candidate not quarantined")
	}
	if e := writeJSON(c.pendingPath(), transaction{PriorSHA: strings.Repeat("0", 64), CandidateSHA: candidate}); e != nil {
		t.Fatal(e)
	}
	if e := c.recover(); e == nil {
		t.Fatal("unverified backup accepted")
	}
	b, _ = os.ReadFile(binary)
	if string(b) != "prior verified binary" {
		t.Fatal("failed rollback gate mutated binary")
	}
}
