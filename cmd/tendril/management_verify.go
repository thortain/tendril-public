package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/thortain/tendril-public/internal/client"
)

func verifyManagementMCP(ctx context.Context, exe, config, device, route string) error {
	if !filepath.IsAbs(exe) || !filepath.IsAbs(config) {
		return errors.New("absolute MCP executable and client config required")
	}
	cmd := exec.CommandContext(ctx, exe, "-config", config)
	hideManagementProcess(cmd)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "tendril-management-setup", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		return err
	}
	defer s.Close()
	catalog, err := s.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	hasDevices := false
	for _, tool := range catalog.Tools {
		if tool.Name == "devices" {
			hasDevices = true
		}
	}
	if !hasDevices {
		return errors.New("MCP devices tool unavailable")
	}
	r, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "devices", Arguments: map[string]any{}})
	if err != nil {
		return err
	}
	if r.IsError {
		return errors.New("MCP device discovery failed; inspect controller authorization and reachability")
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		return err
	}
	var inventory client.Devices
	if err = json.Unmarshal(b, &inventory); err != nil {
		return err
	}
	found, online := false, false
	for _, d := range inventory.Devices {
		if d.ID == device && d.Route == route {
			found = true
			online = d.Online
		}
	}
	if device != "" && !found {
		return errors.New("local enrolled identity missing from controller inventory")
	}
	output(map[string]any{"mcp_verified": true, "tools": len(catalog.Tools), "devices": len(inventory.Devices), "local_endpoint_found": found, "local_endpoint_online": online})
	return nil
}
