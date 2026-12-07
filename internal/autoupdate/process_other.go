//go:build !windows && !linux && !android

package autoupdate

import "os/exec"

func quiet(cmd *exec.Cmd) {}
