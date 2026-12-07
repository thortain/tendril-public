package main

import (
	"context"
	"errors"
	"flag"
	"net/http"
	"time"

	"github.com/thortain/tendril-public/internal/client"
	"github.com/thortain/tendril-public/internal/management"
	"github.com/thortain/tendril-public/internal/protocol"
)

func runManagement(args []string) error {
	if len(args) == 0 {
		return errors.New("management discover|pair|grant|verify [options]")
	}
	f := flag.NewFlagSet("management "+args[0], flag.ContinueOnError)
	endpoint := f.String("endpoint-config", "", "absolute installed endpoint configuration")
	state := f.String("state", "", "dedicated per-operator private directory")
	config := f.String("config", "", "controller operator client configuration (grant)")
	mcpExe := f.String("mcp", "", "packaged MCP executable (verify)")
	device := f.String("device", "", "exact device ID (grant)")
	route := f.String("route", "", "exact enrolled route (grant)")
	key := f.String("expected-key", "", "expected device public key SHA256 (grant)")
	enabled := f.Bool("enable", false, "authorize this endpoint's local administrators to pair management identities")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	switch args[0] {
	case "verify":
		return verifyManagementMCP(ctx, *mcpExe, *config, *device, *route)
	case "discover":
		d, err := management.Discover(*endpoint)
		if err == nil {
			output(d)
		}
		return err
	case "pair":
		c, err := management.Pair(ctx, *endpoint, *state)
		if err != nil {
			return err
		}
		path, err := management.WriteClientConfig(c)
		if err == nil {
			output(map[string]any{"client_config": path, "paired": true})
		}
		return err
	case "grant":
		c, err := client.New(*config)
		if err != nil {
			return err
		}
		var reply any
		err = c.Call(ctx, http.MethodPost, "/v1/management-grants", protocol.ManagementGrant{DeviceID: *device, Route: *route, ExpectedPublicKeySHA256: *key, Enabled: *enabled}, &reply)
		if err == nil {
			output(reply)
		}
		return err
	default:
		return errors.New("unknown management operation")
	}
}
