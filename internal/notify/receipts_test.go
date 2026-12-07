package notify

import (
	"testing"
	"time"
)

func TestReceiptPreventsRepeatedDelivery(t *testing.T) {
	dir := t.TempDir()
	if e := consume(dir, "job-1"); e != nil {
		t.Fatal(e)
	}
	if e := consume(dir, "job-1"); e == nil {
		t.Fatal("duplicate accepted")
	}
	if e := consume(dir, "job-2"); e != nil {
		t.Fatal(e)
	}
}
func TestExpiredNotificationNeverInvokesProvider(t *testing.T) {
	now := time.Now()
	persisted, called := false, false
	if got := deliver(now.Add(-time.Millisecond), func() error { persisted = true; return nil }, func() error { called = true; return nil }); got != "expired" || persisted || called {
		t.Fatalf("expired request reached provider: %s %t %t", got, persisted, called)
	}
	if got := deliver(time.Now().Add(20*time.Millisecond), func() error { time.Sleep(40 * time.Millisecond); return nil }, func() error { called = true; return nil }); got != "expired" || called {
		t.Fatalf("receipt delay crossed expiry: %s %t", got, called)
	}
}
