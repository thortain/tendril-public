package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestWriteJobResultKeepsCapturedBytes(t *testing.T) {
	dir := t.TempDir()
	// NUL, CR/LF and invalid UTF-8 on purpose: the CLI must not turn captured
	// output into something text-shaped.
	raw := []byte("a\x00b\r\nc\xe9\xff\xfeend")
	code := 3
	j := protocol.Job{ID: "job-7f3a", State: "failed", Result: protocol.Result{
		ExitCode: &code, Stdout: raw, Stderr: []byte(""), Encoding: "utf-8",
		Truncated: true, Termination: "exited", SHA256: "ab12", Size: int64(len(raw)),
	}}
	sum, e := writeJobResult(filepath.Join(dir, "res"), j)
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(filepath.Join(dir, "res", "job-7f3a.stdout"))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("stdout bytes changed: %q", got)
	}
	// An empty-but-present stream is a fact, not an absence.
	er, e := os.ReadFile(filepath.Join(dir, "res", "job-7f3a.stderr"))
	if e != nil {
		t.Fatalf("an empty stderr stream must still be written: %v", e)
	}
	if len(er) != 0 {
		t.Fatalf("stderr bytes: %q", er)
	}
	// A stream the endpoint never captured gets no file.
	if _, e := os.Stat(filepath.Join(dir, "res", "job-7f3a.content")); !os.IsNotExist(e) {
		t.Fatalf("uncaptured content produced a file")
	}
	// Permission bits exist only where the OS honors them. On Windows, os.MkdirAll and
	// os.WriteFile ignore their mode argument: the directory and its files inherit the
	// parent ACL, and os.Stat then reports 0o777/0o666 however private the requested mode
	// was. So the owner-only guarantee is asserted on Unix, and the Windows gap is stated
	// in the development log and OPERATIONS instead of being papered over by a weaker test.
	if runtime.GOOS != "windows" {
		if fi, e := os.Stat(filepath.Join(dir, "res")); e != nil || fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("result directory must not be group/world readable: %v %v", fi.Mode(), e)
		}
		// Captured output is device data: every written file must be owner-only.
		// Checking only the directory would let 0o644 files through it.
		for _, name := range []string{"job-7f3a.stdout", "job-7f3a.stderr"} {
			fi, e := os.Stat(filepath.Join(dir, "res", name))
			if e != nil {
				t.Fatal(e)
			}
			if fi.Mode().Perm()&0o177 != 0 {
				t.Fatalf("%s mode %v must be owner-only", name, fi.Mode().Perm())
			}
		}
	}
	b, _ := json.Marshal(sum)
	for _, want := range []string{`"encoding":"utf-8"`, `"truncated":true`, `"exit_code":3`, `"termination":"exited"`, `"sha256":"ab12"`, `"captured":["stdout","stderr"]`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("summary lost %s: %s", want, b)
		}
	}
	if n := sum["bytes"].(map[string]int64)["stdout"]; n != int64(len(raw)) {
		t.Fatalf("summary byte count %d want %d", n, len(raw))
	}
}

func TestWriteJobResultRefusesUnsettledJobsAndUnsafeIDs(t *testing.T) {
	dir := t.TempDir()
	for _, st := range []string{"queued", "accepted", "starting", "running"} {
		_, e := writeJobResult(dir, protocol.Job{ID: "job-1", State: st})
		if e == nil || !strings.Contains(e.Error(), "no captured output exists") {
			t.Fatalf("state %s accepted: %v", st, e)
		}
	}
	// Nothing may have been created for a refused call.
	if ents, e := os.ReadDir(dir); e != nil || len(ents) != 0 {
		t.Fatalf("refused call wrote into the directory: %v %v", ents, e)
	}
	for _, id := range []string{"", "../escape", "a/b", "..hidden", "with space", "x;y", strings.Repeat("z", 201)} {
		if _, e := writeJobResult(dir, protocol.Job{ID: id, State: "succeeded", Result: protocol.Result{Stdout: []byte("x")}}); e == nil {
			t.Fatalf("job id %q was accepted as a file name", id)
		}
	}
	if ents, e := os.ReadDir(dir); e != nil || len(ents) != 0 {
		t.Fatalf("refused ids wrote files: %v %v", ents, e)
	}
}
