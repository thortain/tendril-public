package dashboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLauncherKeyPrivateReplacement(t *testing.T) {
	parent := tempRoot(t)
	dir := filepath.Join(parent, "dashboard")
	if err := os.Mkdir(dir, 0777); err != nil {
		t.Fatal(err)
	}
	privateTestBroadenPermissions(t, dir)
	before := privateTestPermissions(t, parent)
	for _, key := range []string{"first-test-key", "replacement-test-key"} {
		if err := writeLauncherKey(dir, "9445", key); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "launcher-9445.key"))
		if err != nil || string(got) != key {
			t.Fatal("launcher key was not published intact")
		}
		privateTestAssertPermissions(t, dir, true)
		privateTestAssertPermissions(t, filepath.Join(dir, "launcher-9445.key"), false)
	}
	if privateTestPermissions(t, parent) != before {
		t.Fatal("parent directory permissions changed")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "launcher-9445.key" {
		t.Fatal("unexpected temporary files after key publication")
	}
}

func TestLauncherKeyRefusesRedirectedTargets(t *testing.T) {
	parent := tempRoot(t)
	target := filepath.Join(parent, "outside")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(parent, "redirect")
	if err := os.Symlink(target, dirLink); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if err := writeLauncherKey(dirLink, "9445", "test-key"); err == nil {
		t.Fatal("directory symlink accepted")
	}
	if err := writeLauncherKey(filepath.Join(dirLink, "nested"), "9445", "test-key"); err == nil {
		t.Fatal("ancestor symlink accepted")
	}
	if _, err := os.Stat(filepath.Join(target, "nested")); !os.IsNotExist(err) {
		t.Fatal("created a directory through the refused symlink")
	}
	dir := filepath.Join(parent, "dashboard")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(target, "unchanged")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "launcher-9445.key")); err != nil {
		t.Fatal(err)
	}
	if err := writeLauncherKey(dir, "9445", "test-key"); err == nil {
		t.Fatal("key symlink accepted")
	}
	if content, err := os.ReadFile(outside); err != nil || string(content) != "unchanged" {
		t.Fatal("refused key target was modified")
	}
}

func TestLauncherKeyRejectsInvalidDestination(t *testing.T) {
	if err := writeLauncherKey("relative", "9445", "test-key"); err == nil {
		t.Fatal("relative state directory accepted")
	}
	parent := tempRoot(t)
	if err := writeLauncherKey(filepath.Join(parent, "unused"), "../other", "test-key"); err == nil {
		t.Fatal("port path traversal accepted")
	}
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeLauncherKey(file, "9445", "test-key"); err == nil {
		t.Fatal("file accepted as state directory")
	}
}

func tempRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if p, e := filepath.EvalSymlinks(dir); e == nil {
		return p
	}
	return dir
}
