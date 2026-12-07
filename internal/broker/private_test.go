package broker

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func privateInitConfig(dir string) Config {
	return Config{StateDir: dir, ServerName: "broker.example.invalid", Listen: "192.168.1.10:9443", API: "127.0.0.1:9444", AllowedCIDRs: []string{"192.168.1.0/24"}}
}

func TestInitializationPrivateStorage(t *testing.T) {
	parent := tempRoot(t)
	state, clientDir := filepath.Join(parent, "state"), filepath.Join(parent, "client")
	for _, dir := range []string{state, clientDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		privateTestPrepareACL(t, dir, dir == state)
	}
	parentBefore := privateTestPermissions(t, parent)
	client := filepath.Join(clientDir, "client.json")
	c := privateInitConfig(state)
	if err := Init(c, client); err != nil {
		t.Fatal(err)
	}
	privateTestAssertPermissions(t, state, true, true)
	privateTestAssertPermissions(t, clientDir, true, false)
	for _, name := range []string{"ca.key", "ca.pem", "server.key", "server.pem", "client.token", "host.json"} {
		privateTestAssertPermissions(t, filepath.Join(state, name), false, true)
	}
	privateTestAssertPermissions(t, client, false, false)
	if privateTestPermissions(t, parent) != parentBefore {
		t.Fatal("initializer changed parent permissions")
	}
	before, err := os.ReadFile(filepath.Join(state, "ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Init(c, client); err == nil {
		t.Fatal("initializer replaced existing state")
	}
	after, err := os.ReadFile(filepath.Join(state, "ca.key"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed initialization changed existing CA key")
	}
	h, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
}

func TestInitializationRejectsUnsafeOutputsBeforeSecrets(t *testing.T) {
	parent := tempRoot(t)
	state := filepath.Join(parent, "state")
	client := filepath.Join(parent, "existing-client.json")
	if err := os.WriteFile(client, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Init(privateInitConfig(state), client); err == nil {
		t.Fatal("existing client configuration was replaced")
	}
	if _, err := os.Stat(filepath.Join(state, "ca.key")); !os.IsNotExist(err) {
		t.Fatal("secret was written before validating all output destinations")
	}
	data, err := os.ReadFile(client)
	if err != nil || string(data) != "unchanged" {
		t.Fatal("existing client configuration changed")
	}
	if err := Init(privateInitConfig("relative-state"), filepath.Join(parent, "new-client.json")); err == nil {
		t.Fatal("relative initialization directory accepted")
	}
	if err := Init(privateInitConfig(state), filepath.Join(state, "ca.key")); err == nil {
		t.Fatal("client configuration may overwrite CA key")
	}
}

func TestInitializationRefusesLinks(t *testing.T) {
	parent := tempRoot(t)
	outside := filepath.Join(parent, "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	client := filepath.Join(parent, "client", "client.json")
	if err := Init(privateInitConfig(filepath.Join(link, "state")), client); err == nil {
		t.Fatal("initialization followed an ancestor link")
	}
	if _, err := os.Stat(filepath.Join(outside, "state")); !os.IsNotExist(err) {
		t.Fatal("initialization created directories through a refused link")
	}
	state := filepath.Join(parent, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "unchanged")
	if err := os.WriteFile(target, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(state, "server.key")); err != nil {
		t.Fatal(err)
	}
	if err := Init(privateInitConfig(state), client); err == nil {
		t.Fatal("initialization accepted an existing key link")
	}
	if _, err := os.Stat(filepath.Join(state, "ca.key")); !os.IsNotExist(err) {
		t.Fatal("secret was written before rejecting a linked key destination")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "unchanged" {
		t.Fatal("linked target changed")
	}
}
