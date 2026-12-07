package endpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/protocol"
)

func fileContentSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:]), nil
}

func fileOperation(r protocol.Request) protocol.Result {
	result := protocol.Result{Encoding: "raw-bytes"}
	if !filepath.IsAbs(r.Path) {
		result.Error = "ABSOLUTE_PATH_REQUIRED"
		return result
	}
	var err error
	switch r.Operation {
	case "files.read":
		result.Content, err = boundedRead(r.Path, protocol.MaxContent)
		if err == nil {
			result.Size = int64(len(result.Content))
			h := sha256.Sum256(result.Content)
			result.SHA256 = hex.EncodeToString(h[:])
		}
	case "files.stat":
		var info os.FileInfo
		info, err = os.Stat(r.Path)
		if err == nil {
			result.Size = info.Size()
			result.Entries = []protocol.FileEntry{{Name: info.Name(), Size: info.Size(), IsDir: info.IsDir()}}
		}
	case "files.list":
		var info os.FileInfo
		info, err = os.Stat(r.Path)
		if err != nil {
			break
		}
		if !info.IsDir() {
			err = fmt.Errorf("NOT_A_DIRECTORY")
			break
		}
		var f *os.File
		f, err = os.Open(r.Path)
		if err == nil {
			var entries []os.DirEntry
			entries, err = f.ReadDir(257)
			f.Close()
			// ReadDir with n>0 returns EOF only when there are no remaining entries.
			if len(entries) > 0 || err == io.EOF {
				err = nil
			}
			if len(entries) > 256 {
				entries = entries[:256]
				result.Truncated = true
			}
			for _, entry := range entries {
				info, e := entry.Info()
				if e != nil {
					err = e
					break
				}
				result.Entries = append(result.Entries, protocol.FileEntry{Name: entry.Name(), Size: info.Size(), IsDir: info.IsDir()})
			}
		}
	case "files.write":
		switch r.WriteMode {
		case "create":
			if r.ExpectedSHA256 != "" {
				err = fmt.Errorf("UNSUPPORTED_GUARANTEE: expected_sha256 applies to replace mode only")
				break
			}
			var f *os.File
			f, err = os.OpenFile(r.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err == nil {
				_, err = f.Write(r.Content)
				if err == nil {
					err = f.Sync()
				}
				e := f.Close()
				if err == nil {
					err = e
				}
				if err == nil {
					err = syncDirectory(filepath.Dir(r.Path))
				}
			}
			// A partial create is left in place on write/fsync failure. Never remove a
			// path whose ownership another process may have changed in the meantime.
		case "replace":
			if r.ExpectedSHA256 != "" {
				var cur string
				cur, err = fileContentSHA256(r.Path)
				if err != nil {
					if os.IsNotExist(err) {
						err = fmt.Errorf("FILE_CONFLICT: expected content absent")
					}
					break
				}
				if cur != r.ExpectedSHA256 {
					err = fmt.Errorf("FILE_CONFLICT: content changed (current sha256 %s)", cur)
					break
				}
			}
			err = atomicWrite(r.Path, r.Content, 0600)
		default:
			err = fmt.Errorf("UNSUPPORTED_WRITE_MODE")
		}
		if err == nil {
			h := sha256.Sum256(r.Content)
			result.SHA256 = hex.EncodeToString(h[:])
			result.Size = int64(len(r.Content))
		}
	default:
		err = fmt.Errorf("CAPABILITY_UNSUPPORTED")
	}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}
