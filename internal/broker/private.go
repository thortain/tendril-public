package broker

import (
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// prepareInitialization secures only the two explicitly selected directories.
// It never changes a parent directory's permissions or replaces existing files.
type initializationStorage struct {
	roots    map[string]*os.Root
	releases []func()
}

func (s *initializationStorage) Close() {
	for _, root := range s.roots {
		root.Close()
	}
	for i := len(s.releases) - 1; i >= 0; i-- {
		s.releases[i]()
	}
}

func prepareInitialization(c Config, clientPath string) (*initializationStorage, error) {
	dirs := []string{filepath.Clean(c.StateDir), filepath.Dir(clientPath)}
	outputs := []string{clientPath}
	for _, name := range []string{"ca.key", "ca.pem", "server.key", "server.pem", "client.token", "host.json"} {
		outputs = append(outputs, filepath.Join(c.StateDir, name))
	}
	return preparePrivateStorage(dirs, outputs)
}

// preparePrivateStorage secures only explicitly selected directories. Snapshot
// creation passes its private staging directory, never the output's parent.
func preparePrivateStorage(dirs, outputs []string) (*initializationStorage, error) {
	seen := map[string]bool{}
	for _, path := range outputs {
		if !filepath.IsAbs(path) {
			return nil, errors.New("initialization paths must be absolute and local")
		}
		if err := privateLocalPath(path); err != nil {
			return nil, err
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return nil, errors.New("initialization output paths must be distinct")
		}
		seen[key] = true
		if _, err := os.Lstat(path); err == nil {
			return nil, errors.New("initialization output already exists; refusing replacement")
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) || filepath.Dir(dir) == dir {
			return nil, errors.New("initialization requires dedicated absolute directories")
		}
		if err := privateLocalPath(dir); err != nil {
			return nil, err
		}
		for path := dir; ; path = filepath.Dir(path) {
			if err := privateCheckTarget(path, true); err != nil && !os.IsNotExist(err) {
				return nil, fmt.Errorf("unsafe initialization directory: %w", err)
			}
			if filepath.Dir(path) == path {
				break
			}
		}
	}
	storage := &initializationStorage{roots: map[string]*os.Root{}}
	release := storage.Close
	for _, dir := range dirs {
		if storage.roots[dir] != nil {
			continue
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			release()
			return nil, err
		}
		before, err := os.Lstat(dir)
		if err != nil {
			release()
			return nil, err
		}
		closePrivate, err := privateSecureDirectory(dir)
		if err != nil {
			release()
			return nil, fmt.Errorf("protect initialization directory: %w", err)
		}
		storage.releases = append(storage.releases, closePrivate)
		root, err := os.OpenRoot(dir)
		if err != nil {
			release()
			return nil, err
		}
		opened, statErr := root.Stat(".")
		if statErr == nil && !os.SameFile(before, opened) {
			statErr = errors.New("initialization directory changed during setup")
		}
		if statErr == nil {
			statErr = privateVerifyRoot(root)
		}
		if statErr != nil {
			root.Close()
			release()
			return nil, statErr
		}
		storage.roots[dir] = root
	}
	return storage, nil
}

// Exclusive creation prevents a pre-existing file, hard link or reparse point
// from redirecting a secret write or retaining its own permissive file ACL.
func (s *initializationStorage) writeFile(path string, data []byte) error {
	root := s.roots[filepath.Dir(path)]
	if root == nil {
		return errors.New("unprepared initialization directory")
	}
	f, err := root.OpenFile(filepath.Base(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return privateSyncRoot(root)
}

func (s *initializationStorage) writePEM(path, typ string, b []byte) error {
	return s.writeFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: b}))
}

func (s *initializationStorage) writeJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFile(path, b)
}
