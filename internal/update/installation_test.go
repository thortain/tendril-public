package update

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func installationRelease() InstallationRelease {
	r := InstallationRelease{Format: "tendril-installation-v1"}
	for _, role := range []string{"tendril-endpoint", "tendril-updater", "tendril-host"} {
		m := manifest()
		m.Component, m.SourceCommit = role, strings.Repeat("a", 40)
		m.Artifacts = m.Artifacts[:1]
		m.Artifacts[0].File = role + ".exe"
		r.Components = append(r.Components, m)
	}
	return r
}

func TestInstallationSelectsOnlyLocallyInstalledRoles(t *testing.T) {
	pub, priv, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	r := installationRelease()
	env, err := SignInstallation(r, priv)
	if err != nil {
		t.Fatal(err)
	}
	now := r.Components[0].Built.Add(time.Hour)
	installed := map[string]string{"tendril-endpoint": "0.1.0", "tendril-updater": "0.1.0"}
	parts, err := env.Select(pub, installed, "windows", "amd64", now)
	if err != nil || len(parts) != 2 || parts[1].Manifest.Component != "tendril-updater" {
		t.Fatal(parts, err)
	}
	for _, bad := range []func(){
		func() { installed["unknown"] = "0.1.0" },
		func() { delete(installed, "unknown"); installed["tendril-updater"] = "0.3.0" },
		func() { installed["tendril-updater"] = "0.1.0"; now = r.Components[0].Expires },
	} {
		bad()
		if _, err = env.Select(pub, installed, "windows", "amd64", now); err == nil {
			t.Fatal("invalid installation accepted")
		}
	}
	now = r.Components[0].Built
	if _, err = env.Select(pub, installed, "android", "arm64", now); err == nil {
		t.Fatal("missing target accepted")
	}
	env.Release.Components[0].Version = "0.4.0"
	if _, err = env.Select(pub, installed, "windows", "amd64", now); !errors.Is(err, ErrTrust) {
		t.Fatal("tamper accepted", err)
	}
}

func TestInstallationRejectsMixedOrIncompletePublications(t *testing.T) {
	_, key, _ := GenerateKey()
	for _, bad := range []func(*InstallationRelease){
		func(r *InstallationRelease) { r.Components = r.Components[:1] },
		func(r *InstallationRelease) { r.Components[1].SourceCommit = strings.Repeat("b", 40) },
		func(r *InstallationRelease) { r.Components[1].Artifacts[0].File = r.Components[0].Artifacts[0].File },
		func(r *InstallationRelease) { r.Components[1].Component = "tendril-host" },
		func(r *InstallationRelease) { r.Components[2].Component = "other" },
	} {
		r := installationRelease()
		bad(&r)
		if _, err := SignInstallation(r, key); err == nil {
			t.Fatal("invalid release was signed")
		}
	}
}
