package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/broker"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"time"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	args := os.Args[1:]
	action := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		if (args[i] == "backup" || args[i] == "restore") && action == "" {
			action = args[i]
			continue
		}
		rest = append(rest, args[i])
	}
	args = rest
	config := flag.String("config", "", "host config path")
	service := flag.Bool("service", false, "run as native Windows service")
	version := flag.Bool("version", false, "print version")
	out := flag.String("out", "", "backup snapshot path (backup)")
	in := flag.String("in", "", "backup snapshot path (restore)")
	state := flag.String("state", "", "fresh state directory (restore)")
	flag.CommandLine.Parse(args)
	if *version {
		fmt.Printf("%s (wire protocol %s)\n", protocol.BuildVersion, protocol.Version)
		return
	}
	if action == "backup" {
		if *config == "" || *out == "" {
			log.Fatal("backup requires -config host.json -out snapshot.tar.gz")
		}
		var c broker.Config
		b, e := os.ReadFile(*config)
		if e != nil {
			log.Fatal(e)
		}
		if e = json.Unmarshal(b, &c); e != nil {
			log.Fatal(e)
		}
		if e = broker.Backup(c.StateDir, *out); e != nil {
			log.Fatal(e)
		}
		log.Printf("backup written: %s", *out)
		return
	}
	if action == "restore" {
		if *in == "" || *state == "" {
			log.Fatal("restore requires -in snapshot.tar.gz -state fresh-directory")
		}
		if e := broker.Restore(*in, *state); e != nil {
			log.Fatal(e)
		}
		log.Printf("state restored to %s with a new broker identity; stop the previous broker, start tendril-host -config %s, and deliberately allow the broker change on selected endpoints", *state, filepath.Join(*state, "host.json"))
		return
	}
	// ready is closed by the broker once both listeners are bound;
	// the service handler refuses to report Running before then (#153).
	ready := make(chan struct{})
	run := func(ctx context.Context) error {
		b, e := os.ReadFile(*config)
		if e != nil {
			return e
		}
		var c broker.Config
		if e = json.Unmarshal(b, &c); e != nil {
			return e
		}
		h, e := broker.Open(c)
		if e != nil {
			return e
		}
		defer h.Close()
		h.OnReady = func() {
			// Named in the log so a rehearsal can assert the readiness signal
			// actually fires in a real broker process, not only in a unit test
			// of the waiting decision (#153).
			log.Printf("listeners ready: device %s, client API %s", c.Listen, c.API)
			close(ready)
		}
		return h.Serve(ctx)
	}
	if *service {
		// Under a service manager there is no console, so the only durable
		// record of why the broker stopped is this sink. It lives beside the
		// config the service already reads; a Windows exit code alone would
		// leave only "Incorrect function" behind (#153).
		report := func(e error) {
			log.Printf("tendril-host stopped: %v", e)
			if fe := appendStartupFailure(failureSinkPath(*config), time.Now(), e); fe != nil {
				log.Printf("startup-failure sink write failed: %v", fe)
			}
		}
		if e := runService(run, report, ready); e != nil {
			// Failing to reach the service control manager never runs the
			// broker at all, so there is no console and no broker log either -
			// the incident in #153 looked exactly like this: exit code 1, no
			// client API, no trace of why. Name it as its own kind of failure
			// rather than letting the sink stay silent.
			report(fmt.Errorf("service control manager: %w", e))
			log.Fatal(e)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if e := run(ctx); e != nil {
		log.Fatal(e)
	}
}
