// Package buildinfo reports provenance from the executable itself.
package buildinfo

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
)

type Info struct {
	Version  string `json:"version"`
	Commit   string `json:"commit,omitempty"`
	Modified bool   `json:"modified"`
	Known    bool   `json:"source_known"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Go       string `json:"go"`
}

func Current(version string) Info {
	i := Info{Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Go: runtime.Version()}
	if b, ok := debug.ReadBuildInfo(); ok {
		for _, s := range b.Settings {
			switch s.Key {
			case "vcs.revision":
				i.Commit = s.Value
				i.Known = s.Value != ""
			case "vcs.modified":
				i.Modified = s.Value == "true"
			}
		}
	}
	return i
}

// Handle never starts listeners or reads private configuration.
func Handle(version string) bool {
	if len(os.Args) != 2 {
		return false
	}
	switch os.Args[1] {
	case "-build-info", "--build-info":
		_ = json.NewEncoder(os.Stdout).Encode(Current(version))
		return true
	case "-version", "--version":
		fmt.Println(version)
		return true
	}
	return false
}

// Summary labels unreported and modified source explicitly.
func (i Info) Summary() string {
	if !i.Known || i.Commit == "" {
		return i.Version + " · source not reported"
	}
	sha := i.Commit
	if len(sha) > 12 {
		sha = sha[:12]
	}
	suffix := ""
	if i.Modified {
		suffix = " · modified source"
	}
	return i.Version + " · " + sha + suffix
}
