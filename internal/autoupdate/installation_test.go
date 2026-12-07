package autoupdate

import (
	"context"
	"github.com/thortain/tendril-public/internal/protocol"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real on-disk component swaps exercise partial replacement and durable
// receipts independently of system service registration on the test machine.
func TestInstallationSwapRestoresAllComponentsAndRetainsConfirmedReceipt(t *testing.T) {
	dir := t.TempDir()
	v := installation{config: Config{StateDir: dir}}
	tx := installationTransaction{Attempt: strings.Repeat("1", 32), Release: strings.Repeat("2", 64)}
	for _, role := range []string{"tendril-endpoint", "tendril-updater", "tendril-host"} {
		f := installedFile{role: role, path: filepath.Join(dir, role)}
		if err := os.WriteFile(f.path, []byte("old "+role), 0700); err != nil {
			t.Fatal(err)
		}
		old, _ := digest(f.path)
		if err := copyReplace(f.path, v.cache(old)); err != nil {
			t.Fatal(err)
		}
		newPath := filepath.Join(dir, "signed-candidate")
		if err := os.WriteFile(newPath, []byte("new "+role), 0700); err != nil {
			t.Fatal(err)
		}
		newHash, _ := digest(newPath)
		if err := copyReplace(newPath, v.cache(newHash)); err != nil {
			t.Fatal(err)
		}
		v.files = append(v.files, f)
		tx.Changes = append(tx.Changes, installationChange{role, old, newHash})
	}
	ctx := context.Background()
	if _, err := v.swap(ctx, tx, false); err != nil {
		t.Fatal(err)
	}
	// A crash halfway through rollback leaves both known versions on disk.
	if err := copyReplace(v.cache(tx.Changes[0].Before), v.files[0].path); err != nil {
		t.Fatal(err)
	}
	if _, err := v.swap(ctx, tx, true); err != nil {
		t.Fatal(err)
	}
	for n, c := range tx.Changes {
		if hash, _ := digest(v.files[n].path); hash != c.Before {
			t.Fatal("incomplete rollback", c.Role)
		}
	}
	if _, err := v.swap(ctx, tx, false); err != nil {
		t.Fatal(err)
	}
	tx.Result = "updated"
	if err := writeJSON(v.pending(), tx); err != nil {
		t.Fatal(err)
	}
	id, result, err := v.recover(ctx)
	if err != nil || id != tx.Attempt || result != "updated" {
		t.Fatal("lost confirmed outcome", id, result, err)
	}
	if err = v.acknowledge(id, "failed"); err == nil {
		t.Fatal("confirmed update recorded as failed")
	}
	if err = v.acknowledge(id, result); err != nil {
		t.Fatal(err)
	}
	for n, c := range tx.Changes {
		if hash, _ := digest(v.files[n].path); hash != c.After {
			t.Fatal("confirmed version changed on recovery")
		}
		if _, err := os.Stat(v.cache(c.Before)); !os.IsNotExist(err) {
			t.Fatal("orphan cache")
		}
	}
}

func TestControllerLegacyStagingMustBeCompleteAndIdle(t *testing.T) {
	now := time.Now()
	base := protocol.Transfer{State: "staged", Direction: "upload", Offset: 1024, Size: 1024, Updated: now.Add(-time.Hour)}
	if !idleStagedUpload(base, now) {
		t.Fatal("durable idle upload blocked restart")
	}
	for _, bad := range []func(*protocol.Transfer){func(x *protocol.Transfer) { x.Offset-- }, func(x *protocol.Transfer) { x.Direction = "download" }, func(x *protocol.Transfer) { x.Updated = now }, func(x *protocol.Transfer) { x.Updated = time.Time{} }, func(x *protocol.Transfer) { x.State = "opening" }} {
		x := base
		bad(&x)
		if idleStagedUpload(x, now) {
			t.Fatal("in-flight work treated as durable")
		}
	}
}

func TestCheckInstallationFeedRejectsInvalidManifestWithoutStartingUpdate(t *testing.T) {
	// The manager checks its own executable as well as the fixture files. Go
	// can launch the test binary through a Windows short-name temporary path;
	// relaunch this one test by its canonical name so that it reaches the
	// manifest validation it is intended to exercise.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	if !samePath(self, canonical) {
		if os.Getenv("TENDRIL_CANONICAL_INSTALLATION_TEST") == "1" {
			t.Fatal("canonical test process still has an aliased executable path")
		}
		cmd := exec.Command(canonical, "-test.run=^TestCheckInstallationFeedRejectsInvalidManifestWithoutStartingUpdate$")
		cmd.Env = append(os.Environ(), "TENDRIL_CANONICAL_INSTALLATION_TEST=1")
		quiet(cmd)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("canonical fixture process failed: %v\n%s", err, output)
		}
		return
	}
	dir := canonicalTestTempDir(t)
	file := func(name string) string { return filepath.Join(dir, name) }
	for _, name := range []string{"endpoint", "supervisor", "publisher", "installation.json"} {
		if err := os.WriteFile(file(name), []byte("fixture-"+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ep := protocol.Config{StateDir: file("endpoint-state"), PresenceFile: file("presence.json")}
	if err := writeJSON(file("endpoint.json"), ep); err != nil {
		t.Fatal(err)
	}
	c := Config{Binary: file("endpoint"), EndpointConfig: file("endpoint.json"), PublicKey: file("publisher"),
		StateDir: file("supervisor-state"), ManualOnly: true, Feed: file("installation.json")}
	if err := writeJSON(file("supervisor.json"), c); err != nil {
		t.Fatal(err)
	}
	c.SupervisorControl = true
	c.StateDir = file("installation-state")
	c.Installation = &InstallationConfig{SupervisorBinary: file("supervisor"), SupervisorConfig: file("supervisor.json")}
	if err := os.Mkdir(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(c.StateDir, "updater-public-status.json")
	if err := os.WriteFile(receipt, []byte("previous receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	if version, err := CheckInstallationFeed(context.Background(), c); err == nil || !strings.Contains(err.Error(), "invalid character") || version != "" {
		t.Fatalf("invalid publication accepted: %q, %v", version, err)
	}
	for path, want := range map[string]string{c.Binary: "fixture-endpoint", c.Installation.SupervisorBinary: "fixture-supervisor", receipt: "previous receipt"} {
		b, err := os.ReadFile(path)
		if err != nil || string(b) != want {
			t.Fatalf("diagnostic changed %s: %v", path, err)
		}
	}
	entries, err := os.ReadDir(c.StateDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "updater-public-status.json" {
		t.Fatalf("diagnostic left installation work behind: %v %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(ep.StateDir, "update-request.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected drain request: %v", err)
	}
}
