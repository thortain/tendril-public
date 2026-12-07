// Package management owns per-operator management credentials. Endpoint private
// keys are used only for pairing and are never copied into this store.
package management

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

type Store struct {
	root *os.Root
	Path string
}

func OpenStore(path string, create bool) (*Store, error) {
	if !filepath.IsAbs(path) || filepath.Dir(filepath.Clean(path)) == filepath.Clean(path) {
		return nil, errors.New("dedicated absolute management directory required")
	}
	if err := localPath(path); err != nil {
		return nil, err
	}
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		if st, err := os.Lstat(p); err == nil {
			if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				return nil, errors.New("management path contains a link or non-directory")
			}
			if err = checkReparse(p); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	if create {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		if err := os.Mkdir(path, 0700); err == nil {
			if err = protectNewDirectory(path); err != nil {
				return nil, err
			}
		} else if !os.IsExist(err) {
			return nil, err
		}
	}
	r, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	f, err := r.Open(".")
	if err == nil {
		err = checkPrivate(f)
		f.Close()
	}
	if err != nil {
		r.Close()
		return nil, err
	}
	return &Store{root: r, Path: path}, nil
}
func (s *Store) Close() error { return s.root.Close() }
func (s *Store) Read(name string) ([]byte, error) {
	if filepath.Base(name) != name {
		return nil, errors.New("invalid state filename")
	}
	st, err := s.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return nil, errors.New("invalid management state file")
	}
	if err = checkReparse(filepath.Join(s.Path, name)); err != nil {
		return nil, err
	}
	f, err := s.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = checkPrivate(f); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if len(b) > 64<<10 {
		return nil, errors.New("management state file too large")
	}
	return b, err
}
func (s *Store) Write(name string, b []byte, exclusive bool) error {
	if filepath.Base(name) != name || len(b) > 64<<10 {
		return errors.New("invalid management state")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmp := ".pending-" + hex.EncodeToString(nonce[:])
	f, err := createPrivateStateFile(s.root, tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	defer s.root.Remove(tmp)
	if err = checkPrivate(f); err != nil {
		return err
	}
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if exclusive {
		// Atomic, exclusive publication: a crash cannot expose a partial key.
		if err = s.root.Link(tmp, name); err != nil {
			return err
		}
		return syncStore(s.root)
	}
	if st, err := s.root.Lstat(name); err == nil && !st.Mode().IsRegular() {
		return errors.New("state target is not a regular file")
	} else if err == nil {
		if _, err = s.Read(name); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err = s.root.Rename(tmp, name); err != nil {
		return err
	}
	return syncStore(s.root)
}
