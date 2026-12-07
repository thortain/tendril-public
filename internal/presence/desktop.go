//go:build windows || (linux && !android)

package presence

import (
	"context"
	_ "embed"
	"os"
	"runtime"
	"strings"
	"time"

	"fyne.io/systray"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

//go:embed assets/tendril-32.png
var trayPNG []byte

//go:embed assets/tendril.ico
var trayICO []byte

func icon() []byte {
	if runtime.GOOS == "windows" {
		return trayICO
	}
	return trayPNG
}

func ConfigureAutostart(enabled bool) error { return setAutostart(enabled) }

func startupArgs() []string {
	var args []string
	for i := 1; i < len(os.Args); i++ {
		if os.Args[i] == "-autostart" {
			i++
			continue
		}
		if strings.HasPrefix(os.Args[i], "-autostart=") {
			continue
		}
		args = append(args, os.Args[i])
	}
	return args
}

func (a *App) RunNative(ctx context.Context) error {
	if err := desktopAvailable(); err != nil {
		return err
	}
	systray.Run(func() {
		systray.SetIcon(icon())
		startNotification(ctx, a.StateDir)
		systray.SetTitle("Tendril")
		systray.SetTooltip("Tendril")
		status := systray.AddMenuItem("Tendril · Checking status…", "")
		status.Disable()
		open := systray.AddMenuItem("Open dashboard", "Open the protected dashboard on this device")
		refresh := systray.AddMenuItem("Refresh status", "")
		auto := systray.AddMenuItemCheckbox("Start at sign-in", "Run the tray when this account signs in", autostartEnabled())
		systray.AddSeparator()
		build := systray.AddMenuItem("Tray "+buildinfo.Current(protocol.BuildVersion).Summary(), "Source revision of this tray application")
		build.Disable()
		quit := systray.AddMenuItem("Quit tray", "The agent service keeps running")
		update := func() {
			s := a.Status()
			status.SetTitle(s.Role + " · " + s.State)
			systray.SetTooltip("Tendril · " + s.State)
		}
		update()
		go func() {
			tick := time.NewTicker(15 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-open.ClickedCh:
					if Open(a.StateDir) != nil {
						status.SetTitle("Could not open dashboard — try again")
					}
				case <-refresh.ClickedCh:
					update()
				case <-auto.ClickedCh:
					wanted := !autostartEnabled()
					if err := setAutostart(wanted); err != nil {
						status.SetTitle("Could not change sign-in startup")
					} else if wanted {
						auto.Check()
					} else {
						auto.Uncheck()
					}
				case <-tick.C:
					update()
				case <-quit.ClickedCh:
					systray.Quit()
					return
				case <-ctx.Done():
					systray.Quit()
					return
				}
			}
		}()
	}, func() {})
	return nil
}
