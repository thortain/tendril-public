package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/presence"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	home, _ := os.UserHomeDir()
	state := flag.String("state-dir", filepath.Join(home, ".local", "share", "tendril", "dashboard"), "absolute private dashboard state directory")
	config := flag.String("config", "", "controller broker client config; omit on endpoints")
	status := flag.String("status-file", "", "sanitized endpoint presence file; omit on controller")
	open := flag.Bool("open", false, "open the running local dashboard")
	launch := flag.Bool("launch-url", false, "print a single-use localhost browser ticket for a trusted local companion; do not log output")
	headless := flag.Bool("headless", false, "serve local dashboard without desktop tray")
	autostart := flag.String("autostart", "", "set current-user startup: on or off")
	flag.Parse()
	if *launch {
		u, err := presence.LaunchURL(*state)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(u)
		return
	}
	if *open {
		if err := presence.Open(*state); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *autostart != "" {
		if *autostart != "on" && *autostart != "off" {
			log.Fatal("autostart must be on or off")
		}
		if err := presence.ConfigureAutostart(*autostart == "on"); err != nil {
			log.Fatal(err)
		}
		return
	}
	a, err := presence.New(presence.Options{Config: *config, StatusFile: *status, StateDir: *state, Headless: *headless})
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	release, err := presence.Lock(*state)
	if err != nil {
		log.Print("Tendril tray is already running or its state directory is unavailable")
		return
	}
	defer release()
	done, err := a.Start(ctx)
	if err != nil {
		log.Fatal(err)
	}
	go func() {
		select {
		case err := <-done:
			if err != nil {
				log.Print("local dashboard stopped")
			}
			stop()
		case <-ctx.Done():
		}
	}()
	if *headless {
		<-ctx.Done()
		return
	}
	if err = a.RunNative(ctx); err != nil {
		log.Print(err)
	}
}
