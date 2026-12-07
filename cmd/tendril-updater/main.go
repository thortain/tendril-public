package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/autoupdate"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"log"
	"os/signal"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	path := flag.String("config", "", "absolute updater config path")
	check := flag.Bool("check-config", false, "validate paths, signing pin and installed endpoint build without starting it")
	checkFeed := flag.Bool("check-installation-feed", false, "verify signed installed-platform release artifacts without applying an update")
	prepare := flag.Bool("prepare-restart", false, "request an idle disconnect before explicitly changing the service action")
	service := flag.Bool("service", false, "run as the TendrilEndpoint Windows service supervisor")
	flag.Parse()
	if *path == "" {
		log.Fatal("-config is required")
	}
	c, e := autoupdate.Load(*path)
	if e != nil {
		log.Fatal(e)
	}
	if *checkFeed {
		if *service || *prepare || *check || c.Installation == nil {
			log.Fatal("use -check-installation-feed with an installation manager configuration")
		}
		version, err := autoupdate.CheckInstallationFeed(context.Background(), c)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Verified installation release %s\n", version)
		return
	}
	if *check {
		if e = autoupdate.Preflight(context.Background(), c); e != nil {
			log.Fatal(e)
		}
		return
	}
	if *prepare {
		if e = autoupdate.Prepare(context.Background(), c); e != nil {
			log.Fatal(e)
		}
		return
	}
	if *service {
		if e = runService(c); e != nil {
			log.Fatal(e)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), stopSignals()...)
	defer cancel()
	if e = autoupdate.Run(ctx, c); e != nil {
		log.Fatal(e)
	}
}
