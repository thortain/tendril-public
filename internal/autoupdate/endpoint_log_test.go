package autoupdate

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestEndpointLogStaysBoundedDuringWritesAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "endpoint.log")
	log, err := openEndpointLog(path, 20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = log.Write([]byte("0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	if _, err = log.Write([]byte("newest")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "newest" {
		t.Fatalf("rotation: %q %v", got, err)
	}
	if n, err := log.Write([]byte("01234567890123456789012345")); err != nil || n != 26 {
		t.Fatalf("large write: %d %v", n, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "67890123456789012345" {
		t.Fatalf("tail: %q %v", got, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = log.Write([]byte("abc")) }()
	}
	wg.Wait()
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() > 20 {
		t.Fatalf("log size: %v %v", info, err)
	}
	if err := os.WriteFile(path, make([]byte, 21), 0600); err != nil {
		t.Fatal(err)
	}
	log, err = openEndpointLog(path, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Fatalf("oversized existing log: %v %v", info, err)
	}
}
