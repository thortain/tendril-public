package update

import (
	"debug/buildinfo"
	"errors"
	"regexp"
)

var sourceRevision = regexp.MustCompile("^[0-9a-f]{40}$")

// VerifyComponent binds a verified release to the installed role and to the
// Go executable actually present in the artifact. This works across targets
// without executing a candidate with service privileges.
func VerifyComponent(m Manifest, a Artifact, path, component string) error {
	switch component {
	case "tendril-endpoint", "tendril-updater", "tendril-host":
	default:
		return errors.New("UPDATE_COMPONENT_INVALID")
	}
	if m.Component != component || !sourceRevision.MatchString(m.SourceCommit) {
		return errors.New("UPDATE_COMPONENT_MISMATCH")
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return err
	}
	settings := make(map[string]string, len(info.Settings))
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if info.Path != "github.com/thortain/tendril-public/cmd/"+component ||
		settings["vcs.revision"] != m.SourceCommit || settings["vcs.modified"] != "false" ||
		settings["GOOS"] != a.OS || settings["GOARCH"] != a.Arch {
		return errors.New("UPDATE_BINARY_PROVENANCE_MISMATCH")
	}
	return nil
}
