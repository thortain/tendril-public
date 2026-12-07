//go:build windows

package dashboard

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func privateLocalPath(path string) error {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' || strings.Contains(path[2:], ":") {
		return errors.New("dashboard state directory must use a local drive path; UNC and device paths are unsupported")
	}
	p, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return err
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
		return nil
	default:
		return errors.New("dashboard state directory must be on a local drive")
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

func privateDescriptor(directory bool) (*windows.SECURITY_DESCRIPTOR, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	flags := ""
	if directory {
		flags = "OICI"
	}
	return windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + u.User.Sid.String() + ")(A;" + flags + ";FA;;;SY)(A;" + flags + ";FA;;;BA)")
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
		return nil, errors.New("dashboard state target must be a real directory")
	}
	ownerSD, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err == nil {
		owner, _, ownerErr := ownerSD.Owner()
		u, tokenErr := windows.GetCurrentProcessToken().GetTokenUser()
		if ownerErr != nil {
			err = ownerErr
		} else if tokenErr != nil {
			err = tokenErr
		} else if owner == nil || (owner.String() != u.User.Sid.String() && owner.String() != "S-1-5-18" && owner.String() != "S-1-5-32-544") {
			err = errors.New("dashboard state directory has an untrusted owner")
		}
	}
	if err != nil {
		closeHandle()
		return nil, err
	}
	sd, err := privateDescriptor(true)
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

func privateSecureFile(_ *os.File, path string) error {
	sd, err := privateDescriptor(false)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	// Explicit protection is retained by the same-directory atomic rename; it
	// does not depend on later changes to inherited permissions.
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return err
	}
	actual, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	return privateVerifyACL(actual, sd)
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
		return errors.New("private dashboard ACL could not be verified")
	}
	return nil
}

func privateSyncDirectory(string) error { return nil }

func privateVerifyRoot(*os.Root) error { return nil }
