//go:build windows

package dashboard

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func privateTestBroadenPermissions(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

func privateTestPermissions(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func privateTestAssertPermissions(t *testing.T, path string, directory bool) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("ACL is not protected from inheritance")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 3 {
		t.Fatal("expected exactly three explicit access rules")
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{u.User.Sid.String(): false, "S-1-5-18": false, "S-1-5-32-544": false}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if _, ok := want[sid]; !ok || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != 0x1f01ff {
			t.Fatal("unexpected access rule in private ACL")
		}
		want[sid] = true
		flags := byte(0)
		if directory {
			flags = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
		}
		if ace.Header.AceFlags != flags {
			t.Fatal("unexpected inherited or inheritable access rule")
		}
	}
	for _, found := range want {
		if !found {
			t.Fatal("required principal missing from private ACL")
		}
	}
}

func TestLauncherKeyRejectsWindowsNetworkAndDevicePaths(t *testing.T) {
	for _, path := range []string{`\\server\share\dashboard`, `\\?\C:\dashboard`, `\\.\C:\dashboard`, `C:\dashboard:stream`} {
		if err := writeLauncherKey(path, "9445", "test-key"); err == nil {
			t.Fatalf("unsafe Windows path accepted: %s", path)
		} else if strings.Contains(err.Error(), "test-key") {
			t.Fatal("launcher secret appeared in an error")
		}
	}
}
