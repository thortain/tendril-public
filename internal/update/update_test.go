package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// manifest() is anchored to a fixed window: Built 2026-10-28T00:00:00Z,
// Expires 2026-10-31T00:00:00Z. Verification instants must be derived from that
// window, never taken from time.Now(): a wall-clock now makes the suite rot on
// a calendar boundary instead of failing on a contract change. That is exactly
// what happened on 2026-10-31, when an otherwise unchanged tree went red with
// UPDATE_EXPIRED. The boundary cases below pin the window as a tested contract.
func manifest() Manifest {
	b := time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)
	return Manifest{
		Version: "0.2.0", Built: b, Expires: b.Add(72 * time.Hour),
		Artifacts: []Artifact{{OS: "windows", Arch: "amd64", File: "tendril-host.exe", SHA256: strings.Repeat("ab", 32), Size: 10}, {OS: "linux", Arch: "amd64", File: "tendril-endpoint", SHA256: strings.Repeat("cd", 32), Size: 20}},
	}
}

func TestSignVerifyRoundTripAndPolicy(t *testing.T) {
	pub, priv, e := GenerateKey()
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	env, e := Sign(priv, manifest())
	if e != nil {
		t.Fatal(e)
	}
	m, e := Verify(env, pub, "0.1.0", false, now)
	if e != nil || m.Version != "0.2.0" {
		t.Fatalf("verify: %v %+v", e, m)
	}
	if _, e = Verify(env, pub, "0.2.0", false, now); e != nil {
		t.Fatalf("equal version must be admissible (reinstall): %v", e)
	}
	_, e = Verify(env, pub, "0.3.0", false, now)
	if e == nil || !strings.Contains(e.Error(), "UPDATE_DOWNGRADE") {
		t.Fatalf("downgrade must be rejected: %v", e)
	}
	if _, e = Verify(env, pub, "0.3.0", true, now); e != nil {
		t.Fatalf("flagged downgrade must be admissible: %v", e)
	}
	// Untrusted key.
	pub2, _, _ := GenerateKey()
	if _, e = Verify(env, pub2, "0.1.0", false, now); !errors.Is(e, ErrTrust) {
		t.Fatalf("untrusted key must fail: %v", e)
	}
	// Expired but correctly signed.
	if _, e = Verify(env, pub, "0.1.0", false, now.Add(73*time.Hour)); e == nil || !strings.Contains(e.Error(), "UPDATE_EXPIRED") {
		t.Fatalf("expired release must be rejected: %v", e)
	}
	// The expiry window admits every instant before Expires and refuses at it:
	// the final instant inside still admits, the expiry instant itself refuses.
	// Pinning both edges makes the fixture window a tested contract, so a future
	// edit moves a named boundary instead of silently deciding when releases
	// stop being installable.
	if _, e = Verify(env, pub, "0.1.0", false, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC).Add(-time.Nanosecond)); e != nil {
		t.Fatalf("last instant inside the window must still admit: %v", e)
	}
	if _, e = Verify(env, pub, "0.1.0", false, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)); e == nil || !strings.Contains(e.Error(), "UPDATE_EXPIRED") {
		t.Fatalf("the expiry instant itself must refuse: %v", e)
	}
	// Tamper: same signature, changed manifest content (deep copy first so
	// the shared artifact slice is not aliased).
	bad := env
	bad.Manifest.Artifacts = append([]Artifact{}, env.Manifest.Artifacts...)
	bad.Manifest.Artifacts[0].SHA256 = strings.Repeat("ef", 32)
	if _, e = Verify(bad, pub, "0.1.0", false, now); !errors.Is(e, ErrTrust) {
		t.Fatalf("tampered manifest must fail trust: %v", e)
	}
	// Disallowed shape stays invalid even before trust.
	broken := env
	broken.Manifest.Version = "latest"
	if _, e = Verify(broken, pub, "0.1.0", false, now); !errors.Is(e, ErrBad) {
		t.Fatalf("bad version shape: %v", e)
	}
	dup := manifest()
	dup.Artifacts = append(dup.Artifacts, dup.Artifacts[0])
	if _, e = Verify(Envelope{Manifest: dup, Signature: env.Signature}, pub, "0.1.0", false, now); !errors.Is(e, ErrBad) {
		t.Fatalf("duplicate artifact entry: %v", e)
	}
	if !env.Manifest.Artifacts[0].Match("windows", "amd64") || env.Manifest.Artifacts[0].Match("windows", "arm64") {
		t.Fatal("artifact match")
	}
}

func TestVersionsAndEnvelopeShape(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{{"0.2.0", "0.1.9", 1}, {"1.0.0", "1.0.1", -1}, {"1.0.0-rc1", "1.0.0", -1}, {"1.0.0", "1.0.0-rc1", 1}, {"0.1.0-dev", "0.1.0-dev", 0}, {"1.0.0-rc.10", "1.0.0-rc.2", 1}, {"1.0.0-rc.1", "1.0.0-rc.1.1", -1}, {"1.0.0-1", "1.0.0-alpha", -1}, {"1.0.0+first", "1.0.0+second", 0}} {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%s,%s)=%d want %d", tc.a, tc.b, got, tc.want)
		}
	}
	pub, priv, _ := GenerateKey()
	env, e := Sign(priv, manifest())
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(env)
	var back Envelope
	if e := json.Unmarshal(b, &back); e != nil {
		t.Fatal(e)
	}
	// Round-trip intent: an envelope that survives marshal/unmarshal must still
	// verify. The instant comes from the fixture window, not the wall clock, so
	// this asserts the encoding rather than today's date.
	fixtureTime := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	if _, e = Verify(back, pub, "0.1.0", false, fixtureTime); e != nil {
		t.Fatalf("envelope round-trip: %v", e)
	}
	if _, e = Verify(Envelope{Manifest: manifest(), Signature: "zz"}, pub, "0.1.0", false, fixtureTime); !errors.Is(e, ErrTrust) {
		t.Fatalf("bad signature encoding: %v", e)
	}
	if _, e = DecodeManifest(append(b[:len(b)-2], ',', '}')); e == nil {
		t.Fatal("manifest decode must reject envelope fields and invalid manifest")
	}
}

func TestVerifyBinaryGate(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/candidate"
	body := []byte("candidate binary bytes for the gate")
	if e := os.WriteFile(path, body, 0700); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(body)
	m := manifest()
	m.Artifacts = []Artifact{{OS: "testos", Arch: "testarch", File: "candidate", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}}
	pub, priv, _ := GenerateKey()
	env, e := Sign(priv, m)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	if _, a, e := VerifyBinary(env, pub, "0.1.0", false, now, "testos", "testarch", path); e != nil || a.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("gate must admit the exact candidate: %v", e)
	}
	if _, _, e := VerifyBinary(env, pub, "0.1.0", false, now, "testos", "otherarch", path); e == nil || !strings.Contains(e.Error(), "UPDATE_UNSUPPORTED") {
		t.Fatalf("missing platform: %v", e)
	}
	if _, _, e := VerifyBinary(env, pub, "0.1.0", false, now, "testos", "testarch", path+".missing"); e == nil {
		t.Fatal("missing candidate file must fail")
	}
	truncated := dir + "/trunc"
	if e := os.WriteFile(truncated, body[:10], 0700); e != nil {
		t.Fatal(e)
	}
	if _, _, e := VerifyBinary(env, pub, "0.1.0", false, now, "testos", "testarch", truncated); e == nil || !strings.Contains(e.Error(), "UPDATE_CANDIDATE_MISMATCH") {
		t.Fatalf("candidate not matching the signed manifest: %v", e)
	}
	if _, _, e := VerifyBinary(env, pub, "0.3.0", false, now, "testos", "testarch", path); e == nil || !strings.Contains(e.Error(), "UPDATE_DOWNGRADE") {
		t.Fatalf("policy must apply before the candidate hash: %v", e)
	}
}
