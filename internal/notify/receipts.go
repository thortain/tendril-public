package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"
)

var ErrNoSession = errors.New("no active graphical session")
var ErrProviderUnavailable = errors.New("notification provider unavailable")
var errExpired = errors.New("notification expired")

// Receipt IDs are retained for at least one day, far beyond the 30s job
// admission window. No live request can be repeated after a receipt is pruned.
func consume(state, id string) error {
	if id == "" || len(id) > 128 {
		return errors.New("invalid receipt")
	}
	dir := filepath.Join(state, "notification-receipts")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	if len(entries) >= 1000 {
		for _, entry := range entries {
			i, e := entry.Info()
			if e == nil && i.Mode().IsRegular() && time.Since(i.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
		entries, e = os.ReadDir(dir)
		if e != nil || len(entries) >= 1000 {
			return errors.New("notification receipt capacity reached")
		}
	}
	sum := sha256.Sum256([]byte(id))
	f, e := os.OpenFile(filepath.Join(dir, hex.EncodeToString(sum[:])), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.WriteString("consumed")
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	return e
}

// deliver fences the irreversible provider invocation even if persisting the
// receipt itself stalls across the broker-issued deadline.
func deliver(expires time.Time, persist func() error, invoke func() error) string {
	now := time.Now()
	if expires.IsZero() || !now.Before(expires) || expires.After(now.Add(30*time.Second)) {
		return "expired"
	}
	if persist() != nil {
		return "unknown"
	}
	if !time.Now().Before(expires) {
		return "expired"
	}
	if err := invoke(); err != nil {
		if errors.Is(err, errExpired) {
			return "expired"
		}
		return "unknown"
	}
	return "accepted"
}
