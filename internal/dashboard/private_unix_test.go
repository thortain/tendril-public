//go:build !windows

package dashboard

import (
	"os"
	"testing"
)

func privateTestBroadenPermissions(t *testing.T, path string) {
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

func privateTestAssertPermissions(t *testing.T, path string, directory bool) {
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
