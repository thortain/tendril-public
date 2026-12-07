package broker

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// memWriter guards the buffer because log output can come from other goroutines
// in the same window; an unsynchronised capture would be a data race in the very
// test that exists to prove a background goroutine is alive.
type memWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (m *memWriter) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buf.Write(p)
}

func (m *memWriter) String() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.buf.String()
}

// TestRetentionSweepRepeatsAfterStartup pins the half of the operator promise
// that had never been observed: "at startup and every six hours". The startup
// sweep is easy to reach and is covered elsewhere; the repeat lives in a
// goroutine behind a six-hour timer, which no test could wait for and which,
// when it silently did nothing, looked exactly the same from the outside.
//
// The store starts with no aged record at all, so the sweep line cannot come
// from anything but the repeat: the aged record is inserted only after the
// ticker loop is running.
func TestRetentionSweepRepeatsAfterStartup(t *testing.T) {
	h := fixture(t)
	h.cfg.RetentionHours = 1
	h.cfg.RetentionSweepSeconds = 1

	if h.retentionSweepInterval() != time.Second {
		t.Fatalf("the configured sweep interval is not in force: %v", h.retentionSweepInterval())
	}

	w := &memWriter{}
	old := log.Default().Writer()
	log.Default().SetOutput(w)
	defer log.Default().SetOutput(old)

	ctx, cancel := context.WithCancel(context.Background())
	go h.retentionTickerLoop(ctx)
	t.Cleanup(cancel)

	r := protocol.Request{Version: protocol.Version, RequestID: "req-late", DeviceID: "d", Route: "native", Profile: "operator", Operation: "exec", Executable: "fixture", TimeoutMS: 1000}
	now := time.Now().UTC()
	j := protocol.Job{ID: "aged-after-startup", Request: r, Digest: protocol.Digest(r), State: "succeeded", Created: now.Add(-2 * time.Hour), Updated: now.Add(-2 * time.Hour)}
	if e := h.saveJob(j); e != nil {
		t.Fatal(e)
	}
	if _, e := h.loadJob(j.ID); e != nil {
		t.Fatalf("fixture: the aged record is not in the store to be swept: %v", e)
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		out := w.String()
		if strings.Contains(out, "retention swept") {
			if _, e := h.loadJob(j.ID); e == nil {
				t.Fatalf("a sweep was logged but the aged record is still in the store: %s", out)
			}
			if !strings.Contains(out, "jobs=1") {
				t.Fatalf("the repeat sweep removed something other than the one aged record: %s", out)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no sweep within 15s of a one-second interval - the repeat is not running: %q", w.String())
}

// TestRetentionSweepIntervalDefaults pins the production default so a rehearsal
// knob cannot quietly become the shipped schedule.
func TestRetentionSweepIntervalDefaults(t *testing.T) {
	h := fixture(t)
	if got := h.retentionSweepInterval(); got != 6*time.Hour {
		t.Fatalf("default sweep interval %v, want 6h", got)
	}
	h.cfg.RetentionSweepSeconds = -5
	if got := h.retentionSweepInterval(); got != 6*time.Hour {
		t.Fatalf("a negative interval changed the default: %v", got)
	}
}

// TestNonDefaultBoundsAreAnnouncedAtStartup is the counterweight to the two
// rehearsal knobs: session_idle_seconds and retention_sweep_seconds each shorten
// a documented guarantee, and neither is visible in the capacity read or any
// other operator view. A value left behind after a rehearsal must at least say
// so in the broker log. The default case is asserted too, so the warning cannot
// become background noise that trains an operator to ignore it.
func TestNonDefaultBoundsAreAnnouncedAtStartup(t *testing.T) {
	h := fixture(t)
	w := &memWriter{}
	old := log.Default().Writer()
	log.Default().SetOutput(w)
	defer log.Default().SetOutput(old)

	h.warnNonDefaultBounds()
	if out := w.String(); out != "" {
		t.Fatalf("the defaults were announced anyway: %q", out)
	}

	h.cfg.SessionIdleSeconds = 5
	h.cfg.RetentionSweepSeconds = 900
	h.warnNonDefaultBounds()
	out := w.String()
	for _, needle := range []string{
		"terminal relay idle bound is 5 seconds", "not the default 30 minutes",
		"retention sweep interval is 15m0s", "not the default 6h0m0s",
	} {
		if !strings.Contains(out, needle) {
			t.Fatalf("startup announcement missing %q, got %q", needle, out)
		}
	}

	// Restating the documented default in host.json must not nag the operator.
	w2 := &memWriter{}
	log.Default().SetOutput(w2)
	h.cfg.SessionIdleSeconds = 1800
	h.cfg.RetentionSweepSeconds = 21600
	h.warnNonDefaultBounds()
	log.Default().SetOutput(old)
	if out := w2.String(); out != "" {
		t.Fatalf("the documented defaults, restated in config, were announced: %q", out)
	}
}
