package broker

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Snapshots preserve the CA and device bindings. A restore is a new broker
// installation: endpoints must explicitly accept its fresh broker identity.
var backupFiles = []string{"ca.key", "ca.pem", "server.key", "server.pem", "client.token", "host.json"}

func snapshotPath(path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("snapshot paths must be absolute and local")
	}
	if e := privateLocalPath(path); e != nil {
		return e
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if e := privateCheckTarget(dir, true); e != nil {
			return e
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return nil
}

func Backup(stateDir, out string) (err error) {
	if e := snapshotPath(out); e != nil {
		return e
	}
	if _, e := os.Lstat(out); e == nil {
		return fmt.Errorf("BACKUP_EXISTS: snapshot already exists; choose a new path")
	} else if !os.IsNotExist(e) {
		return e
	}
	if e := privateCheckTarget(filepath.Join(stateDir, "host.db"), false); e != nil {
		return e
	}
	tmpDir, e := os.MkdirTemp(filepath.Dir(out), "tendril-vacuum-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmpDir)
	storage, e := preparePrivateStorage([]string{tmpDir}, nil)
	if e != nil {
		return e
	}
	defer storage.Close()
	vacPath := filepath.Join(tmpDir, "store.db")
	db, e := sql.Open("sqlite", filepath.Join(stateDir, "host.db"))
	if e != nil {
		return e
	}
	if _, e = db.Exec("PRAGMA busy_timeout=5000; VACUUM INTO ?", vacPath); e != nil {
		db.Close()
		return fmt.Errorf("BACKUP_STORE: %w", e)
	}
	if e = db.Close(); e != nil {
		return e
	}
	// The Windows implementation supplies a private DACL at creation; it does
	// not change the destination parent's permissions or inherit broad access.
	f, e := createPrivateSnapshot(out)
	if e != nil {
		return e
	}
	complete := false
	defer func() {
		f.Close()
		if !complete {
			os.Remove(out)
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	add := func(name string, r io.Reader, size int64) error {
		if e := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: size, Format: tar.FormatGNU}); e != nil {
			return e
		}
		_, e := io.Copy(tw, r)
		return e
	}
	vf, e := os.Open(vacPath)
	if e != nil {
		return e
	}
	st, e := vf.Stat()
	if e == nil {
		e = add("host.db", vf, st.Size())
	}
	vf.Close()
	if e != nil {
		return e
	}
	for _, name := range backupFiles {
		b, e := os.ReadFile(filepath.Join(stateDir, name))
		if e != nil {
			return fmt.Errorf("BACKUP_INCOMPLETE: %s: %w", name, e)
		}
		if e = add(name, bytes.NewReader(b), int64(len(b))); e != nil {
			return e
		}
	}
	if e = tw.Close(); e != nil {
		return e
	}
	if e = gz.Close(); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	complete = true
	return nil
}

// Restore refuses existing content, secures only its dedicated target, and
// writes host.json last so a failed/incomplete extraction is not startable.
func Restore(in, stateDir string) error {
	stateDir = filepath.Clean(stateDir)
	if !filepath.IsAbs(stateDir) || filepath.Dir(stateDir) == stateDir {
		return errors.New("restore requires a dedicated absolute state directory")
	}
	if entries, e := os.ReadDir(stateDir); e == nil {
		if len(entries) > 0 {
			return errors.New("RESTORE_TARGET_BUSY: target is not empty")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	storage, e := preparePrivateStorage([]string{stateDir}, nil)
	if e != nil {
		return e
	}
	defer storage.Close()
	root := storage.roots[stateDir]
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	entries, e := dir.ReadDir(1)
	dir.Close()
	if len(entries) > 0 {
		return errors.New("RESTORE_TARGET_BUSY: target is not empty")
	}
	if e != nil && e != io.EOF {
		return e
	}
	f, e := os.Open(in)
	if e != nil {
		return e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	var config Config
	for {
		h, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if h.Typeflag != tar.TypeReg || names[h.Name] || (h.Name != "host.db" && !contains(backupFiles, h.Name)) {
			return fmt.Errorf("RESTORE_UNEXPECTED: invalid or duplicate snapshot entry")
		}
		limit := int64(1 << 20)
		if h.Name == "host.db" {
			limit = 2 << 30
		}
		if h.Size < 0 || h.Size > limit {
			return errors.New("RESTORE_LIMIT: snapshot entry too large")
		}
		if h.Name == "host.json" {
			b, e := io.ReadAll(tr)
			if e != nil {
				return e
			}
			if e = json.Unmarshal(b, &config); e != nil {
				return e
			}
		} else {
			dst, e := root.OpenFile(h.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			_, e = io.Copy(dst, tr)
			if e == nil {
				e = dst.Sync()
			}
			if closeErr := dst.Close(); e == nil {
				e = closeErr
			}
			if e != nil {
				return e
			}
		}
		names[h.Name] = true
	}
	// Consume the gzip trailer as well; tar's logical EOF does not verify it.
	if _, e = io.Copy(io.Discard, gz); e != nil {
		return e
	}
	for _, name := range append([]string{"host.db"}, backupFiles...) {
		if !names[name] {
			return fmt.Errorf("RESTORE_INCOMPLETE: snapshot has no %s", name)
		}
	}
	if config.ServerName == "" || config.Listen == "" || config.API == "" {
		return errors.New("RESTORE_INVALID: incomplete broker configuration")
	}
	config.StateDir = stateDir
	config.BrokerID = ID()
	config.LegacyDeviceCertificates = nil
	return storage.writeJSON(filepath.Join(stateDir, "host.json"), config)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
