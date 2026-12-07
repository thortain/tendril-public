package main

import (
	"context"
	"flag"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/protocol"
	"log"
	"os"
	"os/signal"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	cfg := flag.String("config", "", "local client config path")
	transport := flag.String("transport", "stdio", "MCP transport: stdio or http (Streamable HTTP on loopback only)")
	listen := flag.String("listen", "127.0.0.1:9470", "MCP HTTP loopback listen address")
	tokenFile := flag.String("http-token-file", "", "protected file containing a separate random MCP HTTP bearer token")
	export := flag.String("export-integration", "", "write handover and harness snippets to a new directory, then exit")
	flag.Parse()
	if flag.NArg() != 0 || *cfg == "" {
		log.Fatal("provide -config and named options only")
	}
	if *transport != "stdio" && *transport != "http" {
		log.Fatal("transport must be stdio or http")
	}
	if *export != "" {
		if *transport != "stdio" || *tokenFile != "" {
			log.Fatal("integration export generates stdio snippets; omit HTTP options")
		}
		executable, err := os.Executable()
		if err == nil {
			err = client.ExportMCPIntegration(*export, executable, *cfg)
		}
		if err != nil {
			log.Fatal(err)
		}
		log.Print("Tendril integration bundle created; existing harness settings were not modified")
		return
	}
	if *transport == "stdio" && *tokenFile != "" {
		log.Fatal("-http-token-file requires -transport http")
	}
	c, e := client.New(*cfg)
	if e != nil {
		log.Fatal(e)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if *transport == "http" {
		e = c.RunMCPHTTP(ctx, *listen, *tokenFile)
	} else {
		e = c.RunMCP(ctx)
	}
	if e != nil {
		log.Fatal(e)
	}
}
