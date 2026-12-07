//go:build !windows

package broker

import (
	"os"
	"path/filepath"
	"testing"
)

func privateTestPrepareACL(t *testing.T, path string, _ bool) {
	t.Helper()
	if err := os.Chmod(path, 0777); err != nil {
		t.Fatal(err)
	}
}

func privateTestPermissions(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().String()
}

func privateTestAssertPermissions(t *testing.T, path string, directory, _ bool) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	want := os.FileMode(0600)
	if directory {
		want = 0700
	}
	if info.Mode().Perm() != want {
		t.Fatalf("private mode is %o, want %o", info.Mode().Perm(), want)
	}
}

func TestPrivateProtectSQLiteFiles(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "host.db")
	if e := os.WriteFile(base, []byte("db"), 0644); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(base+"-wal", []byte("wal"), 0666); e != nil {
		t.Fatal(e)
	}
	privateProtectSQLiteFiles(base) // absent -shm must be ignored
	for _, name := range []string{base, base + "-wal"} {
		info, e := os.Stat(name)
		if e != nil {
			t.Fatal(e)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("%s permissions %v, want 600", name, info.Mode().Perm())
		}
	}
}
