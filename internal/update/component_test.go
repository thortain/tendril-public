package update

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestComponentGateBindsRoleBeforeInspectingArtifact(t *testing.T) {
	m := Manifest{Component: "tendril-endpoint", SourceCommit: strings.Repeat("a", 40)}
	for _, role := range []string{"tendril-updater", "tendril-host", "../tendril-host"} {
		if err := VerifyComponent(m, Artifact{}, "absent", role); err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("invalid role reached executable inspection: %v", err)
		}
	}
	if err := VerifyComponent(m, Artifact{}, "absent", "tendril-endpoint"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("matching role did not require the actual executable: %v", err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyComponent(m, Artifact{}, binary, "tendril-endpoint"); err == nil {
		t.Fatal("test executable accepted as an installed endpoint")
	}
}
