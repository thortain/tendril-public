//go:build windows

package broker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func privateLocalPath(path string) error {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || strings.Contains(path[2:], ":") {
		return errors.New("broker initialization state directory must use a local drive path; UNC and device paths are unsupported")
	}
	p, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return err
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
		return nil
	default:
		return errors.New("broker initialization state directory must be on a local drive")
	}
}

func privateCheckTarget(path string, directory bool) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return &os.PathError{Op: "attributes", Path: path, Err: err}
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("reparse points are not allowed")
	}
	if (attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		return errors.New("unexpected file type")
	}
	return nil
}

func privateDescriptor(previous *windows.SECURITY_DESCRIPTOR) (*windows.SECURITY_DESCRIPTOR, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	dacl, _, err := previous.DACL()
	if err != nil {
		return nil, err
	}
	var serviceDeny, serviceAllow string
	// Preserve existing LocalService rules, including their exact access masks
	// and inheritance flags. Do not invent access for an unrelated service.
	if dacl != nil {
		for i := uint32(0); i < uint32(dacl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(dacl, i, &ace); err != nil {
				return nil, err
			}
			if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE && ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE {
				continue
			}
			if (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String() != "S-1-5-19" {
				continue
			}
			flags := ""
			for _, flag := range []struct {
				bit  byte
				name string
			}{{windows.OBJECT_INHERIT_ACE, "OI"}, {windows.CONTAINER_INHERIT_ACE, "CI"}, {windows.NO_PROPAGATE_INHERIT_ACE, "NP"}, {windows.INHERIT_ONLY_ACE, "IO"}} {
				if ace.Header.AceFlags&flag.bit != 0 {
					flags += flag.name
				}
			}
			kind := "A"
			if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
				kind = "D"
			}
			rule := fmt.Sprintf("(%s;%s;0x%x;;;LS)", kind, flags, ace.Mask)
			if kind == "D" {
				serviceDeny += rule
			} else {
				serviceAllow += rule
			}
		}
	}
	return windows.SecurityDescriptorFromString("D:P" + serviceDeny + "(A;OICI;FA;;;" + u.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)" + serviceAllow)
}

func privateSecureDirectory(path string) (func(), error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Hold a handle without delete sharing until publication completes, so this
	// directory cannot be replaced while its ACL and key are being installed.
	h, err := windows.CreateFile(p, windows.READ_CONTROL|windows.WRITE_DAC|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	closeHandle := func() { windows.CloseHandle(h) }
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		closeHandle()
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		closeHandle()
		return nil, errors.New("broker initialization state target must be a real directory")
	}
	ownerSD, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err == nil {
		owner, _, ownerErr := ownerSD.Owner()
		u, tokenErr := windows.GetCurrentProcessToken().GetTokenUser()
		if ownerErr != nil {
			err = ownerErr
		} else if tokenErr != nil {
			err = tokenErr
		} else if owner == nil || (owner.String() != u.User.Sid.String() && owner.String() != "S-1-5-18" && owner.String() != "S-1-5-32-544" && owner.String() != "S-1-5-19") {
			err = errors.New("broker initialization state directory has an untrusted owner")
		}
	}
	if err != nil {
		closeHandle()
		return nil, err
	}
	sd, err := privateDescriptor(ownerSD)
	if err != nil {
		closeHandle()
		return nil, err
	}
	dacl, _, err := sd.DACL()
	if err == nil {
		err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
	if err == nil {
		var actual *windows.SECURITY_DESCRIPTOR
		actual, err = windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err == nil {
			err = privateVerifyACL(actual, sd)
		}
	}
	if err != nil {
		closeHandle()
		return nil, err
	}
	return closeHandle, nil
}

func privateVerifyACL(actual, expected *windows.SECURITY_DESCRIPTOR) error {
	control, _, err := actual.Control()
	if err != nil {
		return err
	}
	// Compare canonical access rules while allowing Windows to retain its
	// bookkeeping flag for automatic inheritance. Protection itself is required.
	a, e := actual.String(), expected.String()
	ai, ei := strings.IndexByte(a, '('), strings.IndexByte(e, '(')
	if control&windows.SE_DACL_PROTECTED == 0 || ai < 0 || ei < 0 || a[ai:] != e[ei:] {
		return errors.New("private broker initialization ACL could not be verified")
	}
	return nil
}

func privateSyncRoot(*os.Root) error { return nil }

// SQLite file modes are meaningless on Windows; the enclosing state directory
// carries the install-time ACL (LocalService/system only), which every file
// inside inherits. Nothing extra to set here.
func privateProtectSQLiteFiles(string) {}

func privateVerifyRoot(*os.Root) error { return nil }
