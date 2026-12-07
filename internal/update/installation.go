package update

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// InstallationRelease binds all component manifests in a release to a common
// revision and version. The installer's local configuration selects its roles.
type InstallationRelease struct {
	Format     string     `json:"format"`
	Components []Manifest `json:"components"`
}

type SignedInstallation struct {
	Release   InstallationRelease `json:"release"`
	Signature string              `json:"signature"`
}

type InstalledComponent struct {
	Manifest Manifest
	Artifact Artifact
}

func (r InstallationRelease) validate() error {
	if r.Format != "tendril-installation-v1" || len(r.Components) < 2 || len(r.Components) > 3 {
		return errors.New("UPDATE_INSTALLATION_INVALID")
	}
	roles := make(map[string]bool)
	files := make(map[string]bool)
	targets := make(map[string]map[string]bool)
	first := r.Components[0]
	for _, m := range r.Components {
		switch m.Component {
		case "tendril-endpoint", "tendril-updater", "tendril-host":
		default:
			return errors.New("UPDATE_COMPONENT_INVALID")
		}
		if roles[m.Component] || m.Validate() != nil || !sourceRevision.MatchString(m.SourceCommit) ||
			m.SourceCommit != first.SourceCommit || m.Version != first.Version ||
			!m.Built.Equal(first.Built) || !m.Expires.Equal(first.Expires) {
			return errors.New("UPDATE_INSTALLATION_MISMATCH")
		}
		roles[m.Component] = true
		targets[m.Component] = make(map[string]bool)
		for _, a := range m.Artifacts {
			name := strings.ToLower(a.File)
			if files[name] {
				return errors.New("UPDATE_ARTIFACT_NAME_COLLISION")
			}
			files[name] = true
			targets[m.Component][a.OS+"/"+a.Arch] = true
			if m.Component == "tendril-host" && a.OS != "windows" {
				return errors.New("UPDATE_HOST_PLATFORM_INVALID")
			}
		}
	}
	if !roles["tendril-endpoint"] || !roles["tendril-updater"] || !maps.Equal(targets["tendril-endpoint"], targets["tendril-updater"]) {
		return errors.New("UPDATE_INSTALLATION_INCOMPLETE")
	}
	return nil
}

func SignInstallation(r InstallationRelease, key ed25519.PrivateKey) (SignedInstallation, error) {
	if err := r.validate(); err != nil {
		return SignedInstallation{}, err
	}
	if len(key) != ed25519.PrivateKeySize {
		return SignedInstallation{}, ErrTrust
	}
	signature := ed25519.Sign(key, []byte(protocol.Digest(r)))
	return SignedInstallation{Release: r, Signature: hex.EncodeToString(signature)}, nil
}

func (e SignedInstallation) Select(key ed25519.PublicKey, installed map[string]string, targetOS, arch string, now time.Time) ([]InstalledComponent, error) {
	sig, err := hex.DecodeString(e.Signature)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, []byte(protocol.Digest(e.Release)), sig) {
		return nil, ErrTrust
	}
	if err := e.Release.validate(); err != nil {
		return nil, err
	}
	if len(installed) == 0 {
		return nil, errors.New("UPDATE_NO_INSTALLED_COMPONENTS")
	}
	var components []InstalledComponent
	for _, m := range e.Release.Components {
		current, ok := installed[m.Component]
		if !ok {
			continue
		}
		if !now.Before(m.Expires) {
			return nil, errors.New("UPDATE_EXPIRED")
		}
		if !verRe.MatchString(current) || CompareVersions(m.Version, current) < 0 {
			return nil, fmt.Errorf("UPDATE_DOWNGRADE: %s", m.Component)
		}
		a, err := m.PickArtifact(targetOS, arch)
		if err != nil {
			return nil, err
		}
		components = append(components, InstalledComponent{Manifest: m, Artifact: a})
	}
	if len(components) != len(installed) {
		return nil, errors.New("UPDATE_INSTALLED_COMPONENT_MISSING")
	}
	return components, nil
}
