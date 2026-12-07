package presence

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tempRoot resolves symlinked temporary-directory parents (macOS exposes
// t.TempDir under the /var symlink) so strict path guards inspect the real
// location instead of rejecting the ancestor chain. Same idiom as the
// internal/dashboard and internal/broker test helpers.
func tempRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if p, e := filepath.EvalSymlinks(dir); e == nil {
		return p
	}
	return dir
}
func TestUnownedListenerCannotReceiveLauncherKeyOrBeReused(t *testing.T) {
	const key = "test-only-protected-launcher-key-0123456789"
	for _, reply := range []string{"unsupported", "forged", "replayed"} {
		t.Run(reply, func(t *testing.T) {
			var requests, credentials, launches atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("Authorization") != "" {
					credentials.Add(1)
				}
				if r.URL.Path == "/api/launch" {
					launches.Add(1)
				}
				if reply == "unsupported" {
					w.WriteHeader(404)
					return
				}
				proof := make([]byte, 32)
				if reply == "replayed" {
					mac := hmac.New(sha256.New, []byte(key))
					mac.Write([]byte("tendril-launch-proof-v1:" + base64.RawURLEncoding.EncodeToString(make([]byte, 32))))
					proof = mac.Sum(nil)
				}
				json.NewEncoder(w).Encode(map[string]string{"proof": base64.RawURLEncoding.EncodeToString(proof), "url": "http://" + r.Host + "/#connect=forged"})
			}))
			defer server.Close()
			address := server.Listener.Addr().String()
			_, port, _ := net.SplitHostPort(address)
			state := tempRoot(t)
			keyPath := filepath.Join(state, "launcher-"+port+".key")
			if err := os.WriteFile(keyPath, []byte(key), 0600); err != nil {
				t.Fatal(err)
			}
			a, err := New(Options{StateDir: state, StatusFile: filepath.Join(tempRoot(t), "status.json")})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := a.start(ctx, address); err == nil {
				t.Fatal("unowned listener accepted as existing dashboard")
			}
			if requests.Load() == 0 || credentials.Load() != 0 || launches.Load() != 0 {
				t.Fatal("ownership failure leaked a credential or skipped the proof exchange")
			}
			if b, err := os.ReadFile(keyPath); err != nil || string(b) != key {
				t.Fatal("occupied listener replaced owner key")
			}
		})
	}
}

func TestMatchingDashboardProofAllowsLaunchAndReuse(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	a, err := New(Options{StateDir: tempRoot(t), StatusFile: filepath.Join(tempRoot(t), "status.json")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done, err := a.start(ctx, address)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("dashboard did not stop")
		}
	})
	for i := 0; i < 2; i++ {
		url, err := launchURLAt(a.StateDir, address)
		if err != nil || !strings.HasPrefix(url, "http://"+address+"/?launch=") || !strings.Contains(url, "#connect=") {
			t.Fatalf("matching dashboard rejected: %v", err)
		}
	}
	if _, err := a.start(ctx, address); err != nil {
		t.Fatalf("authenticated existing dashboard not reused: %v", err)
	}
}
