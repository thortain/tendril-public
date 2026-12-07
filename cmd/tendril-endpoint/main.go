package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"log"
	"os/signal"

	"github.com/thortain/tendril-public/internal/endpoint"
	"github.com/thortain/tendril-public/internal/protocol"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	config := flag.String("config", "", "absolute endpoint config path")
	service := flag.Bool("service", false, "run under Windows Service Control Manager")
	version := flag.Bool("version", false, "print version")
	prepare := flag.Bool("prepare-enrollment", false, "create public enrollment.csr using a local private key")
	complete := flag.String("complete-enrollment", "", "import a public signed enrollment reply JSON file")
	health := flag.String("health", "", "loopback host:port serving local agent health for presence surfaces")
	flag.Parse()
	if *version {
		fmt.Println(protocol.BuildVersion)
		return
	}
	if *config == "" {
		log.Fatal("-config is required")
	}
	if *prepare {
		if *complete != "" || *service {
			log.Fatal("select only one endpoint mode")
		}
		if err := endpoint.PrepareEnrollment(*config); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *complete != "" {
		if *service {
			log.Fatal("select only one endpoint mode")
		}
		if err := endpoint.CompleteEnrollment(*config, *complete); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *service {
		if err := runService(*config, *health); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer cancel()
	if err := endpoint.RunWithHealth(ctx, *config, *health); err != nil {
		log.Fatal(err)
	}
}
