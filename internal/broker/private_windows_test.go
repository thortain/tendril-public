//go:build windows

package broker

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const privateTestServiceMask = 0x1301bf // The standard Windows Modify grant.

func privateTestPrepareACL(t *testing.T, path string, service bool) {
	t.Helper()
	sddl := "D:P(A;OICI;FA;;;WD)"
	if service {
		sddl += "(A;OICI;0x1301bf;;;LS)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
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

func privateTestAssertPermissions(t *testing.T, path string, directory, service bool) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || (directory && control&windows.SE_DACL_PROTECTED == 0) {
		t.Fatal("initialization directory ACL is not protected")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatal("missing private ACL")
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]windows.ACCESS_MASK{u.User.Sid.String(): 0x1f01ff, "S-1-5-18": 0x1f01ff, "S-1-5-32-544": 0x1f01ff}
	if service {
		allowed["S-1-5-19"] = privateTestServiceMask
	}
	found := map[string]bool{}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		mask, ok := allowed[sid]
		if !ok || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != mask {
			t.Fatal("unexpected principal or permission in initialized storage")
		}
		if directory && ace.Header.AceFlags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE {
			t.Fatal("private directory rules do not inherit to new state files")
		}
		found[sid] = true
	}
	for sid := range allowed {
		if !found[sid] {
			t.Fatal("required operator or service access was removed")
		}
	}
}

func TestInitializationRejectsWindowsSharedPaths(t *testing.T) {
	for _, path := range []string{`\\server\share\state`, `\\?\C:\state`, `\\.\C:\state`, `C:\state:stream`} {
		if err := Init(privateInitConfig(path), filepath.Join(t.TempDir(), "client.json")); err == nil {
			t.Fatal("shared or device path accepted")
		}
	}
}
