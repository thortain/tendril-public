//go:build windows

package management

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestManagementStateRejectsBroadACLWithoutRepair(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	s, err := OpenStore(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Write("identity.json", []byte("fixture"), true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + u.User.Sid.String() + ")(A;;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "identity.json")
	if err = windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	s, err = OpenStore(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Read("identity.json"); err == nil {
		t.Fatal("read credentials with broad explicit ACL")
	}
	if err = s.Write("identity.json", []byte("replacement"), false); err == nil {
		t.Fatal("replaced unsafe state")
	}
	// An unsafe file is retained, not overwritten or silently chmod'ed.
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "fixture" {
		t.Fatal("unsafe state was modified")
	}
}

func TestPrivateStateOwnerAndExclusiveCreation(t *testing.T) {
	token := windows.GetCurrentProcessToken()
	t.Logf("elevated process token: %t", token.IsElevated())
	s, err := OpenStore(filepath.Join(t.TempDir(), "operator"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Write("identity.json", []byte("first"), true); err != nil {
		t.Fatal(err)
	}
	if err := s.Write("identity.json", []byte("renewed"), false); err != nil {
		t.Fatal(err)
	}
	f, err := s.root.Open("identity.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := checkPrivate(f); err != nil {
		t.Fatal(err)
	}
	if replacement, err := createPrivateStateFile(s.root, "identity.json"); !os.IsExist(err) {
		if replacement != nil {
			replacement.Close()
		}
		t.Fatalf("existing credential must not be reopened or changed: %v", err)
	}
	data, err := s.Read("identity.json")
	if err != nil || string(data) != "renewed" {
		t.Fatalf("existing state changed: %q, %v", data, err)
	}
	for _, name := range []string{"..", `..\escape`, "../escape", "identity.json:stream"} {
		if file, err := createPrivateStateFile(s.root, name); err == nil {
			file.Close()
			t.Fatalf("accepted invalid relative name %q", name)
		}
	}
}
