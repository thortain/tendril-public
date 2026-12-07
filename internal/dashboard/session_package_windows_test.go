package dashboard

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Opt-in acceptance against the actual packaged companion and CLI. All broker
// traffic terminates in this test. The fixture rejects and counts every write.
func TestPackagedBrowserSessionRecovery(t *testing.T) {
	pkg := os.Getenv("TENDRIL_SESSION_PACKAGE")
	if pkg == "" {
		t.Skip("set TENDRIL_SESSION_PACKAGE for packaged browser acceptance")
	}
	var mutations atomic.Int32
	key := secret()
	broker := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			failure(w, 401, "fixture authorization required")
			return
		}
		if r.Method != "GET" {
			mutations.Add(1)
			failure(w, 405, "read-only fixture")
			return
		}
		const job = `{"job_id":"retained-fixture","device_id":"fixture","route":"native","profile":"operator","operation":"exec","state":"succeeded","request":{"device_id":"fixture","route":"native","profile":"operator","operation":"exec"}}`
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/devices":
			w.Write([]byte(`[{"device_id":"fixture","name":"Session fixture","route":"native","profile":"operator","online":true}]`))
		case "/v1/jobs":
			w.Write([]byte(`{"total":1,"jobs":[` + job + `]}`))
		case "/v1/jobs/retained-fixture":
			w.Write([]byte(job))
		default:
			w.Write([]byte("{}"))
		}
	}))
	defer broker.Close()
	dir := t.TempDir()
	cert := filepath.Join(dir, "ca.pem")
	token := filepath.Join(dir, "client.token")
	config := filepath.Join(dir, "client.json")
	client, _ := json.Marshal(map[string]string{"url": broker.URL, "ca_file": cert, "token_file": token})
	for name, data := range map[string][]byte{cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: broker.Certificate().Raw}), token: []byte(key), config: client} {
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := socket.Addr().String()
	socket.Close()
	_, port, _ := net.SplitHostPort(address)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	state := filepath.Join(dir, "dashboard")
	hidden := &syscall.SysProcAttr{CreationFlags: 0x08000000}
	child := exec.CommandContext(ctx, filepath.Join(pkg, "tendril-dashboard.exe"), "-listen", address, "-state-dir", state, "-config", config)
	child.SysProcAttr = hidden
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); child.Wait() }()
	started := time.Now()
	for {
		if _, err := os.Stat(filepath.Join(state, "launcher-"+port+".key")); err == nil {
			break
		}
		if time.Since(started) > 10*time.Second {
			t.Fatal("packaged companion did not become ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	browser := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "scripts", "lab", "session-recovery-browser.cjs"), pkg, state, port)
	browser.SysProcAttr = hidden
	output, err := browser.CombinedOutput()
	if err != nil {
		t.Fatalf("browser: %v: %s", err, output)
	}
	if mutations.Load() != 0 {
		t.Fatal("session recovery submitted a broker mutation")
	}
	t.Logf("%s; broker writes: %d", output, mutations.Load())
	if native := os.Getenv("TENDRIL_NATIVE_SESSION_CHECK"); native != "" {
		if err := os.WriteFile(filepath.Join(dir, "disposable-session-fixture"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		// The first companion owns its port; the native host must own another.
		sock, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_, otherPort, _ := net.SplitHostPort(sock.Addr().String())
		sock.Close()
		desktop := exec.CommandContext(ctx, native, config, otherPort)
		desktop.SysProcAttr = hidden
		output, err := desktop.CombinedOutput()
		if err != nil {
			t.Fatalf("native desktop: %v: %s", err, output)
		}
		if mutations.Load() != 0 {
			t.Fatal("native recovery submitted a broker mutation")
		}
		t.Logf("%s; broker writes: %d", output, mutations.Load())
	}
}
