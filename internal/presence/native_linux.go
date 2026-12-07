//go:build linux && !android

package presence

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

func desktopAvailable() error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("tray requires a signed-in desktop; use -headless for a local status dashboard")
	}
	c, err := dbus.ConnectSessionBus()
	if err != nil {
		return err
	}
	c.Close()
	return nil
}
func autoPath() string {
	root := os.Getenv("XDG_CONFIG_HOME")
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, "autostart", "tendril.desktop")
}
func desktopEntry() string {
	exe, _ := os.Executable()
	args := append([]string{exe}, startupArgs()...)
	for i, s := range args {
		s = strings.ReplaceAll(s, "%", "%%")
		s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "`", "\\`", "$", "\\$").Replace(s)
		args[i] = "\"" + s + "\""
	}
	return "[Desktop Entry]\nType=Application\nName=Tendril\nComment=Local agent status and dashboard\nExec=" + strings.Join(args, " ") + "\nIcon=" + desktopIconPath() + "\nStartupWMClass=Tendril\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"
}
func autostartEnabled() bool {
	b, e := os.ReadFile(autoPath())
	return e == nil && ownDesktopEntry(string(b))
}
func setAutostart(enabled bool) error {
	for _, value := range append([]string{autoPath()}, startupArgs()...) {
		if strings.ContainsAny(value, "\r\n") {
			return errors.New("startup paths must not contain newlines")
		}
	}
	if enabled {
		if err := installDesktopIcon(); err != nil {
			return err
		}
	}
	p := autoPath()
	b, err := os.ReadFile(p)
	if err == nil && !ownDesktopEntry(string(b)) {
		return errors.New("another Tendril startup entry exists")
	}
	if !enabled {
		if os.IsNotExist(err) {
			return nil
		}
		return os.Remove(p)
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(desktopEntry()), 0600)
}

func desktopIconPath() string {
	home, _ := os.UserHomeDir()
	root := os.Getenv("XDG_DATA_HOME")
	if root == "" {
		root = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(root, "icons", "hicolor", "128x128", "apps", "tendril.png")
}
func installDesktopIcon() error {
	p := desktopIconPath()
	if strings.ContainsAny(p, "\r\n") {
		return errors.New("invalid icon path")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	return os.WriteFile(p, notificationPNG, 0644)
}

// Accept only our exact previous entry when adding the new icon, never an
// unrelated launcher that happens to share the filename.
func ownDesktopEntry(s string) bool {
	current := desktopEntry()
	legacy := strings.Replace(current, "Icon="+desktopIconPath()+"\nStartupWMClass=Tendril\n", "", 1)
	return s == current || s == legacy
}
