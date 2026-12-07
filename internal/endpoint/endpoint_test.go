package endpoint

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// The helper runs as an actual child process under the platform supervisor.
func TestEndpointChildHelper(t *testing.T) {
	mode := os.Getenv("TENDRIL_TEST_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "scheduled":
		f, err := os.OpenFile(os.Getenv("TENDRIL_TEST_LEDGER"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(3)
		}
		f.WriteString("once\n")
		f.Close()
		fmt.Fprintln(os.Stdout, "started-before-completion")
		for i := 0; i < 600; i++ {
			if _, err := os.Stat(os.Getenv("TENDRIL_TEST_RELEASE")); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprintln(os.Stdout, "completed")
	case "argv":
		b, _ := json.Marshal(os.Args[len(os.Args)-1])
		os.Stdout.Write(append(b, 0xff))
	case "output":
		os.Stdout.Write(bytes.Repeat([]byte{0xab}, protocol.MaxOutput*2))
		os.Stderr.Write([]byte("still draining"))
	case "exit":
		os.Exit(17)
	case "parent":
		c := exec.Command(os.Args[0], "-test.run=^TestEndpointChildHelper$")
		silenceChildWindow(c)
		c.Env = overrideEnv(os.Environ(), map[string]string{"TENDRIL_TEST_HELPER": "leaf"})
		if err := c.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stdout, c.Process.Pid)
		time.Sleep(30 * time.Second)
	case "leaf":
		f, err := os.OpenFile(os.Getenv("TENDRIL_TEST_HEARTBEAT"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(3)
		}
		defer f.Close()
		for i := 0; i < 1500; i++ {
			f.Write([]byte("."))
			f.Sync()
			time.Sleep(20 * time.Millisecond)
		}
	default:
		os.Exit(4)
	}
	os.Exit(0)
}

func helperRequest(mode string) protocol.Request {
	return protocol.Request{Executable: os.Args[0], Args: []string{"-test.run=^TestEndpointChildHelper$"}, Env: map[string]string{"TENDRIL_TEST_HELPER": mode}}
}

func TestNativeExecutionPreservesArgumentsOutputAndExit(t *testing.T) {
	r := helperRequest("argv")
	arg := "literal $x ; & | ' \" \\ and café 😀\nsecond line"
	r.Args = append(r.Args, arg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := false
	result, state := execute(ctx, r, func() error { started = true; return nil })
	want, _ := json.Marshal(arg)
	want = append(want, 0xff)
	if state != "succeeded" || !started || !bytes.Equal(result.Stdout, want) || result.Encoding != "raw-bytes" {
		t.Fatalf("native argv/raw output: state=%s start=%v result=%+v", state, started, result)
	}
	result, state = execute(ctx, helperRequest("exit"), func() error { return nil })
	if state != "failed" || result.ExitCode == nil || *result.ExitCode != 17 {
		t.Fatalf("native nonzero exit: %s %+v", state, result)
	}
	result, state = execute(ctx, helperRequest("output"), func() error { return nil })
	if state != "succeeded" || !result.Truncated || len(result.Stdout)+len(result.Stderr) != protocol.MaxOutput {
		t.Fatalf("bounded output did not drain: %s bytes=%d error=%s", state, len(result.Stdout)+len(result.Stderr), result.Error)
	}
}

func TestTimeoutStopsRealChildProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "heartbeat")
	r := helperRequest("parent")
	r.Env["TENDRIL_TEST_HEARTBEAT"] = path
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, state := execute(ctx, r, func() error { return nil })
	if state != "timed_out" || !strings.Contains(result.Termination, "observed stopped") {
		t.Fatalf("process scope termination: %s %+v", state, result)
	}
	a, err := os.ReadFile(path)
	if err != nil || len(a) == 0 {
		t.Fatalf("child did not start and write: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	b, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("child still writes after observed termination: %v", err)
	}
}

func TestJournalDeduplicationRecoveryAndQueuedCancellation(t *testing.T) {
	dir := t.TempDir()
	j, jobs, err := openJournal(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	request := protocol.Request{Version: protocol.Version, RequestID: "request-1", DeviceID: "fixture", Route: "native", Profile: "test", Operation: "files.write", Path: filepath.Join(dir, "effect"), WriteMode: "create", Content: []byte("fixture"), TimeoutMS: 1000}
	job := protocol.Job{ID: "job-1", Digest: protocol.Digest(request), Request: request, State: "queued", Seq: 1, Created: time.Now().UTC(), Expires: time.Now().Add(time.Minute)}
	r := &runner{config: protocol.Config{DeviceID: "fixture", Route: "native", Profile: "test", Capabilities: []string{"files.write"}}, journal: j, jobs: jobs, changed: make(chan struct{}, 1), wake: make(chan struct{}, 1), fatal: make(chan error, 1)}
	first, err := r.accept(job)
	if err != nil {
		t.Fatal(err)
	}
	again, err := r.accept(job)
	if err != nil || first.Seq != again.Seq || len(r.jobs) != 1 {
		t.Fatal("duplicate dispatch changed job")
	}
	changed := job
	changed.Request.Content = []byte("changed")
	changed.Digest = protocol.Digest(changed.Request)
	if _, err = r.accept(changed); err == nil {
		t.Fatal("changed digest was accepted")
	}
	job.CancellationRequested = true
	cancelled, err := r.accept(job)
	if err != nil || cancelled.State != "cancelled" {
		t.Fatalf("queued cancellation not durable: %+v %v", cancelled, err)
	}
	ambiguous := *cancelled
	ambiguous.ID = "job-crash"
	ambiguous.State = "starting"
	if err = j.save(ambiguous); err != nil {
		t.Fatal(err)
	}
	_, recovered, err := openJournal(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if recovered[ambiguous.ID].State != "outcome_unknown" || recovered[job.ID].State != "cancelled" {
		t.Fatal("recovery erased launch uncertainty or cancellation")
	}
	if _, err = os.Stat(request.Path); !os.IsNotExist(err) {
		t.Fatal("journal operations unexpectedly executed the fixture")
	}
}

func TestFileCreateConflictReplaceAndEmptyList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture.bin")
	r := protocol.Request{Operation: "files.list", Path: dir}
	if result := fileOperation(r); result.Error != "" {
		t.Fatal(result.Error)
	}
	r = protocol.Request{Operation: "files.write", Path: path, WriteMode: "create", Content: []byte("original\x00\xff")}
	first := fileOperation(r)
	if first.Error != "" {
		t.Fatal(first.Error)
	}
	r.Content = []byte("wrong")
	if result := fileOperation(r); result.Error == "" {
		t.Fatal("create replaced an existing file")
	}
	b, _ := os.ReadFile(path)
	if !bytes.Equal(b, []byte("original\x00\xff")) {
		t.Fatal("conflict changed persisted contents")
	}
	r.WriteMode = "replace"
	r.Content = []byte("replacement")
	second := fileOperation(r)
	if second.Error != "" {
		t.Fatal(second.Error)
	}
	read := fileOperation(protocol.Request{Operation: "files.read", Path: path})
	if read.Error != "" || read.SHA256 != second.SHA256 || !bytes.Equal(read.Content, r.Content) {
		t.Fatal("readback did not match replacement")
	}
}

func TestCompareAndSwapPreservesConcurrentEdits(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cas.bin")
	original := []byte("v1\x00\xff")
	if res := fileOperation(protocol.Request{Operation: "files.write", Path: path, WriteMode: "create", Content: original}); res.Error != "" {
		t.Fatal(res.Error)
	}
	sum := sha256.Sum256(original)
	expected := hex.EncodeToString(sum[:])

	// A concurrent writer edits the file after the caller last read it.
	if err := os.WriteFile(path, []byte("concurrent edit"), 0600); err != nil {
		t.Fatal(err)
	}
	res := fileOperation(protocol.Request{Operation: "files.write", Path: path, WriteMode: "replace", ExpectedSHA256: expected, Content: []byte("stale overwrite")})
	if res.Error == "" || !strings.HasPrefix(res.Error, "FILE_CONFLICT") {
		t.Fatalf("stale compare-and-swap accepted: %+v", res)
	}
	b, _ := os.ReadFile(path)
	if !bytes.Equal(b, []byte("concurrent edit")) {
		t.Fatal("compare-and-swap overwrote the concurrent edit")
	}

	// Matching content (the concurrent edit) succeeds and reports the new hash.
	cur := sha256.Sum256([]byte("concurrent edit"))
	res = fileOperation(protocol.Request{Operation: "files.write", Path: path, WriteMode: "replace", ExpectedSHA256: hex.EncodeToString(cur[:]), Content: []byte("merged")})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	read := fileOperation(protocol.Request{Operation: "files.read", Path: path})
	if read.Error != "" || !bytes.Equal(read.Content, []byte("merged")) || read.SHA256 != res.SHA256 {
		t.Fatal("readback did not match compare-and-swap replacement")
	}

	// Precondition against a missing file is a conflict, not a silent create.
	res = fileOperation(protocol.Request{Operation: "files.write", Path: filepath.Join(dir, "missing.bin"), WriteMode: "replace", ExpectedSHA256: expected, Content: []byte("x")})
	if res.Error == "" || !strings.HasPrefix(res.Error, "FILE_CONFLICT") {
		t.Fatalf("missing-file precondition: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.bin")); !os.IsNotExist(err) {
		t.Fatal("failed compare-and-swap created a file")
	}
}

func TestRememberBrokerIDFencesIdentityChange(t *testing.T) {
	dir := t.TempDir()
	cfg := protocol.Config{StateDir: dir}
	if e := rememberBrokerID(cfg, "broker-a"); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(dir, "broker-id")); e != nil || string(b) != "broker-a" {
		t.Fatalf("first identity not remembered: %q %v", b, e)
	}
	if e := rememberBrokerID(cfg, "broker-a"); e != nil {
		t.Fatalf("same identity must pass: %v", e)
	}
	if e := rememberBrokerID(cfg, ""); e != nil {
		t.Fatalf("legacy broker without identity must pass: %v", e)
	}
	e := rememberBrokerID(cfg, "broker-b")
	if e == nil || !strings.Contains(e.Error(), "BROKER_IDENTITY_MISMATCH") {
		t.Fatalf("identity change must be refused: %v", e)
	}
	cfg.AllowBrokerChange = true
	if e := rememberBrokerID(cfg, "broker-b"); e != nil {
		t.Fatalf("opt-in change must pass: %v", e)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "broker-id")); string(b) != "broker-b" {
		t.Fatalf("accepted change not persisted: %q", b)
	}
}

func TestJournalPruneKeepsUnackedRecentAndNonTerminal(t *testing.T) {
	dir := t.TempDir()
	j, jobs, err := openJournal(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	base := protocol.Request{RequestID: "r", DeviceID: "d", Route: "native", Profile: "operator", Operation: "exec"}
	add := func(id, state string, seq, ack uint64, age time.Duration) {
		job := protocol.Job{ID: id, Digest: protocol.Digest(base), Request: base, State: state, Seq: seq, Updated: now.Add(-age), AckSeq: ack}
		if err := j.save(job); err != nil {
			t.Fatal(err)
		}
		jobs[id] = job
	}
	add("gone", "succeeded", 3, 3, 3*time.Hour)    // terminal, acked, past window
	add("young", "succeeded", 2, 2, 1*time.Minute) // terminal, acked, fresh
	add("unack", "succeeded", 4, 0, 3*time.Hour)   // terminal, never acked
	add("partial", "succeeded", 5, 4, 3*time.Hour) // acked an older seq only
	add("live", "running", 1, 1, 3*time.Hour)      // non-terminal
	for _, id := range []string{"gone", "young", "unack", "partial", "live"} {
		if _, err := os.Stat(filepath.Join(dir, recordName(id))); err != nil {
			t.Fatalf("record %s should exist before prune: %v", id, err)
		}
	}
	if n := j.pruneLocked(jobs, now, 2*time.Hour); n != 1 {
		t.Fatalf("pruned %d, want exactly 1", n)
	}
	for id, want := range map[string]bool{"gone": false, "young": true, "unack": true, "partial": true, "live": true} {
		_, err := os.Stat(filepath.Join(dir, recordName(id)))
		if (err == nil) != want {
			t.Fatalf("record %s presence %v want %v (err=%v)", id, err == nil, want, err)
		}
		if _, ok := jobs[id]; ok != want {
			t.Fatalf("loaded map %s presence %v want %v", id, ok, want)
		}
	}
	// Ack marks persist to disk: a later session (long retention at open)
	// must see them and then be able to prune with a short window.
	if err := j.markAck(jobs, "partial", 5); err != nil {
		t.Fatal(err)
	}
	j2, jobs2, err := openJournal(dir, 720)
	if err != nil {
		t.Fatal(err)
	}
	if got := jobs2["partial"].AckSeq; got != 5 {
		t.Fatalf("ack mark not persisted: %d", got)
	}
	if n := j2.pruneLocked(jobs2, now, 2*time.Hour); n != 1 || jobs2["partial"].State != "" {
		t.Fatalf("previously unacked-but-now-acked terminal record should prune now: %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, recordName("partial"))); !os.IsNotExist(err) {
		t.Fatalf("pruned record still on disk: %v", err)
	}
}
