//go:build android

package presence

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func shellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }
func ConfigureAutostart(bool) error {
	return errors.New("Android startup is managed by the Termux launcher and optional Termux:Boot")
}

func (a *App) RunNative(ctx context.Context) error {
	command, err := exec.LookPath("termux-notification")
	if err != nil {
		return errors.New("install the matching Termux:API add-on and termux-api package for the persistent notification")
	}
	imagePath := filepath.Join(a.StateDir, "tendril-notification.png")
	if err := os.WriteFile(imagePath, notificationPNG, 0600); err != nil {
		return err
	}
	exe, _ := os.Executable()
	action := shellQuote(exe) + " -state-dir " + shellQuote(a.StateDir) + " -open"
	publish := func(ctx context.Context) error {
		s := a.Status()
		limited, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		return exec.CommandContext(limited, command, "--id", "tendril", "--title", "Tendril agent", "--icon", "usb", "--image-path", imagePath, "--content", s.State+" · "+s.Profile, "--ongoing", "--alert-once", "--priority", "low", "--action", action, "--button1", "Open dashboard", "--button1-action", action).Run()
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = exec.CommandContext(c, "termux-notification-remove", "tendril").Run()
	}()
	maintainNotification(ctx, 30*time.Second, 2*time.Second, publish, func(available bool) {
		if available {
			log.Print("Tendril notification restored")
		} else {
			log.Print("Tendril notification unavailable; retrying. Check Termux:API and notification permission if this persists.")
		}
	})
	return nil
}
