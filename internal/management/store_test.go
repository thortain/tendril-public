package management

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPrivateStateCreationRepeatAndEscape(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	s, err := OpenStore(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Write("identity.json", []byte("original"), true); err != nil {
		t.Fatal(err)
	}
	if err = s.Write("identity.json", []byte("overwrite"), true); !os.IsExist(err) {
		t.Fatal("exclusive creation overwrote identity")
	}
	if err = s.Write("../escaped", []byte("no"), false); err == nil {
		t.Fatal("path escape accepted")
	}
	if err = s.Write("identity.json", []byte("renewed"), false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenStore(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.Read("identity.json")
	if err != nil || string(b) != "renewed" {
		t.Fatal("state did not persist")
	}
}
func TestPublicManagementAddressesRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, a := range []string{"8.8.8.8:443", "[2001:4860:4860::8888]:443", "[fd00::1]:443", "invalid-address"} {
		if c, err := PrivateDial(ctx, a); err == nil {
			c.Close()
			t.Fatal("public or unsupported address accepted")
		}
	}
}
