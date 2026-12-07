package broker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotRestoresPrivateStateWithNewInstallationIdentity(t *testing.T) {
	h := fixture(t)
	parent := tempRoot(t)
	privateTestPrepareACL(t, parent, false)
	before := privateTestPermissions(t, parent)
	snapshot := filepath.Join(parent, "snapshot.tar.gz")
	if e := Backup(h.cfg.StateDir, snapshot); e != nil {
		t.Fatal(e)
	}
	privateTestAssertPermissions(t, snapshot, false, false)
	fresh := filepath.Join(parent, "restored")
	if e := os.Mkdir(fresh, 0700); e != nil {
		t.Fatal(e)
	}
	privateTestPrepareACL(t, fresh, true)
	if e := Restore(snapshot, fresh); e != nil {
		t.Fatal(e)
	}
	privateTestAssertPermissions(t, fresh, true, true)
	for _, name := range append([]string{"host.db"}, backupFiles...) {
		privateTestAssertPermissions(t, filepath.Join(fresh, name), false, true)
	}
	if privateTestPermissions(t, parent) != before {
		t.Fatal("snapshot or restore changed parent permissions")
	}
	b, e := os.ReadFile(filepath.Join(fresh, "host.json"))
	if e != nil {
		t.Fatal(e)
	}
	var c Config
	if e = json.Unmarshal(b, &c); e != nil {
		t.Fatal(e)
	}
	if c.StateDir != fresh || c.BrokerID == "" || c.BrokerID == h.cfg.BrokerID {
		t.Fatal("restored config kept the old state path or installation ID")
	}
	restored, e := Open(c)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Close()
	if restored.cfg.BrokerID == h.cfg.BrokerID {
		t.Fatal("live original and restored broker have indistinguishable identities")
	}
}
