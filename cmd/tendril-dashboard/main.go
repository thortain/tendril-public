package main

import (
	"context"
	"flag"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/dashboard"
	"github.com/thortain/tendril-public/internal/presence"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	config := flag.String("config", "", "protected broker client configuration")
	listen := flag.String("listen", "127.0.0.1:9460", "loopback address (127.0.0.1 only)")
	state := flag.String("state-dir", "", "protected absolute dashboard state directory")
	operatorFile := flag.String("operator-oidc", "", "absolute named operator sign-in configuration for this loopback listener")
	logFile := flag.String("log-file", "", "optional absolute log path in the protected state directory")
	open := flag.Bool("open", false, "open the running local dashboard without starting a server")
	flag.Parse()
	if !filepath.IsAbs(*state) {
		log.Fatal("protected absolute -state-dir is required")
	}
	if *open {
		if *listen != "127.0.0.1:9460" {
			log.Fatal("-open supports only the local dashboard on 127.0.0.1:9460")
		}
		if err := presence.Open(*state); err != nil {
			log.Fatal(err)
		}
		return
	}
	if !filepath.IsAbs(*config) {
		log.Fatal("absolute -config is required in server mode")
	}
	if *logFile != "" {
		if !filepath.IsAbs(*logFile) || filepath.Clean(filepath.Dir(*logFile)) != filepath.Clean(*state) {
			log.Fatal("log file must be inside the protected state directory")
		}
		file, err := os.OpenFile(*logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			log.Fatal("could not open dashboard log")
		}
		defer file.Close()
		log.SetOutput(file)
	}
	c, err := client.New(*config)
	if err != nil {
		log.Fatal(err)
	}
	s, err := dashboard.New(c, *listen)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *operatorFile != "" {
		if !filepath.IsAbs(*operatorFile) {
			log.Fatal("absolute operator configuration required")
		}
		f, err := os.Open(*operatorFile)
		if err != nil {
			log.Fatal("could not open operator configuration")
		}
		err = s.EnableOperatorSignIn(ctx, f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("Tendril dashboard: http://%s", *listen)
	if err := s.Serve(ctx, *state); err != nil {
		log.Fatal(err)
	}
}
