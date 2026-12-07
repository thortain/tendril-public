// Package update implements signed release manifests: operator custody of an
// Ed25519 signing key, tamper-evident manifests, and verification gates an
// installer must pass before swapping a binary.
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

type Artifact struct {
	OS     string `json:"os"`
	Arch   string `json:"arch"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest describes one release. Version must be strictly newer than the
// running BuildVersion unless the installer explicitly allows otherwise;
// Expires bounds how long the manifest stays acceptable, so an old signed
// release cannot be replayed indefinitely.
type Manifest struct {
	Component    string     `json:"component,omitempty"`
	SourceCommit string     `json:"source_commit,omitempty"`
	Version      string     `json:"version"`
	Built        time.Time  `json:"built"`
	Expires      time.Time  `json:"expires"`
	Artifacts    []Artifact `json:"artifacts"`
}

type Envelope struct {
	Manifest  Manifest `json:"manifest"`
	Signature string   `json:"signature"`
}

var (
	verRe    = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	shaRe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileRe   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	osarch   = regexp.MustCompile(`^[a-z0-9]+$`)
	ErrBad   = errors.New("UPDATE_INVALID: manifest does not satisfy the release contract")
	ErrTrust = errors.New("UPDATE_UNTRUSTED: signature does not match the pinned signing key")
)

func (m Manifest) Validate() error {
	if !verRe.MatchString(m.Version) {
		return fmt.Errorf("%w: version must be x.y.z with optional pre-release tag", ErrBad)
	}
	if m.Built.IsZero() || m.Expires.IsZero() {
		return fmt.Errorf("%w: built and expires are required", ErrBad)
	}
	if !m.Expires.After(m.Built) {
		return fmt.Errorf("%w: expiry precedes build time", ErrBad)
	}
	if len(m.Artifacts) == 0 {
		return fmt.Errorf("%w: at least one artifact is required", ErrBad)
	}
	seen := map[string]bool{}
	for _, a := range m.Artifacts {
		if a.File == "." || a.File == ".." || !osarch.MatchString(a.OS) || !osarch.MatchString(a.Arch) || !fileRe.MatchString(a.File) || !shaRe.MatchString(a.SHA256) || a.Size <= 0 {
			return fmt.Errorf("%w: artifact os/arch/file/sha256/size invalid", ErrBad)
		}
		k := a.OS + "/" + a.Arch
		if seen[k] {
			return fmt.Errorf("%w: duplicate artifact for %s", ErrBad, k)
		}
		seen[k] = true
	}
	return nil
}

// CompareVersions returns -1, 0 or 1; a pre-release tag orders below the
// release it tags.
func CompareVersions(a, b string) int {
	a, b = strings.SplitN(a, "+", 2)[0], strings.SplitN(b, "+", 2)[0]
	pa, pb := strings.SplitN(a, "-", 2), strings.SplitN(b, "-", 2)
	numeric := func(a, b string) int {
		a = strings.TrimLeft(a, "0")
		b = strings.TrimLeft(b, "0")
		if len(a) < len(b) {
			return -1
		}
		if len(a) > len(b) {
			return 1
		}
		return strings.Compare(a, b)
	}
	aa, bb := strings.Split(pa[0], "."), strings.Split(pb[0], ".")
	if len(aa) != 3 || len(bb) != 3 {
		return strings.Compare(a, b)
	}
	for i := range aa {
		if c := numeric(aa[i], bb[i]); c != 0 {
			return c
		}
	}
	if len(pa) == 1 && len(pb) == 1 {
		return 0
	}
	if len(pa) == 1 {
		return 1
	}
	if len(pb) == 1 {
		return -1
	}
	aa, bb = strings.Split(pa[1], "."), strings.Split(pb[1], ".")
	digits := regexp.MustCompile("^[0-9]+$")
	for i := 0; i < len(aa) && i < len(bb); i++ {
		na, nb := digits.MatchString(aa[i]), digits.MatchString(bb[i])
		c := 0
		switch {
		case na && nb:
			c = numeric(aa[i], bb[i])
		case na:
			c = -1
		case nb:
			c = 1
		default:
			c = strings.Compare(aa[i], bb[i])
		}
		if c != 0 {
			return c
		}
	}
	if len(aa) < len(bb) {
		return -1
	}
	if len(aa) > len(bb) {
		return 1
	}
	return 0
}

func GenerateKey() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(nil)
}

func Sign(key ed25519.PrivateKey, m Manifest) (Envelope, error) {
	if e := m.Validate(); e != nil {
		return Envelope{}, e
	}
	sig := ed25519.Sign(key, []byte(protocol.Digest(m)))
	return Envelope{Manifest: m, Signature: hex.EncodeToString(sig)}, nil
}

// Verify checks the manifest contract, expiry, version policy and signature
// against the pinned public key. allowDowngrade admits versions older than
// the running one; equal versions are always admitted (reinstall).
func Verify(env Envelope, pub ed25519.PublicKey, current string, allowDowngrade bool, now time.Time) (Manifest, error) {
	m := env.Manifest
	if e := m.Validate(); e != nil {
		return m, e
	}
	if !verRe.MatchString(current) {
		return m, fmt.Errorf("%w: current version is invalid", ErrBad)
	}
	sig, e := hex.DecodeString(env.Signature)
	if e != nil || len(sig) != ed25519.SignatureSize {
		return m, ErrTrust
	}
	if !ed25519.Verify(pub, []byte(protocol.Digest(m)), sig) {
		return m, ErrTrust
	}
	if !now.Before(m.Expires) {
		return m, fmt.Errorf("UPDATE_EXPIRED: manifest expired %s; a disallowed release is rejected even when correctly signed", m.Expires.UTC().Format(time.RFC3339))
	}
	switch CompareVersions(m.Version, current) {
	case -1:
		if !allowDowngrade {
			return m, fmt.Errorf("UPDATE_DOWNGRADE: %s is older than running %s; pass the explicit downgrade flag to accept", m.Version, current)
		}
	}
	return m, nil
}

func (a Artifact) Match(osName, arch string) bool { return a.OS == osName && a.Arch == arch }

// PickArtifact returns the artifact for the given platform.
func (m Manifest) PickArtifact(osName, arch string) (Artifact, error) {
	for _, a := range m.Artifacts {
		if a.Match(osName, arch) {
			return a, nil
		}
	}
	return Artifact{}, fmt.Errorf("UPDATE_UNSUPPORTED: no artifact for %s/%s", osName, arch)
}

// VerifyBinary applies the full release policy and then proves a staged
// local file is exactly the manifest's artifact for this platform. Update
// helpers gate the service swap on this before touching a running service.
func VerifyBinary(env Envelope, pub ed25519.PublicKey, current string, allowDowngrade bool, now time.Time, osName, arch, path string) (Manifest, Artifact, error) {
	m, e := Verify(env, pub, current, allowDowngrade, now)
	if e != nil {
		return m, Artifact{}, e
	}
	a, e := m.PickArtifact(osName, arch)
	if e != nil {
		return m, a, e
	}
	return m, a, VerifyArtifact(path, a)
}

// VerifyArtifact checks bytes against an artifact selected from an already
// signature-verified manifest.
func VerifyArtifact(path string, a Artifact) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("UPDATE_INVALID_CANDIDATE: %s is not a regular file", path)
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != a.SHA256 || st.Size() != a.Size {
		return fmt.Errorf("UPDATE_CANDIDATE_MISMATCH: %s hashes %s at %d bytes; the signed manifest names %s at %d bytes", path, got, st.Size(), a.SHA256, a.Size)
	}
	return nil
}

func LoadKeyFile(path string, private bool) ([]byte, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	s := strings.TrimSpace(string(b))
	if private && !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(s) {
		return nil, errors.New("signing key file must hold 128 hex characters")
	}
	if !private && !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(s) {
		return nil, errors.New("signing public key file must hold 64 hex characters")
	}
	return hex.DecodeString(s)
}

func SaveKeyFile(path string, b []byte, perm os.FileMode) error {
	return os.WriteFile(path, append([]byte(hex.EncodeToString(b)), '\n'), perm)
}

// DecodeManifest reads a manifest JSON document (unsigned).
func DecodeManifest(b []byte) (Manifest, error) {
	var m Manifest
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if e := d.Decode(&m); e != nil {
		return m, fmt.Errorf("UPDATE_INVALID: %w", e)
	}
	return m, m.Validate()
}
