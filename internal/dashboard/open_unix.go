//go:build !windows

package dashboard

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// OpenURL hands a validated dashboard URL to the platform browser opener.
func OpenURL(value string) error {
	program := "xdg-open"
	if runtime.GOOS == "darwin" {
		program = "open"
	}
	if runtime.GOOS == "android" || strings.Contains(os.Getenv("PREFIX"), "com.termux") {
		program = "termux-open-url"
	}
	return exec.Command(program, value).Run()
}
