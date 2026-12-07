package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
)

// ExportMCPIntegration writes connection references, never credential contents.
// The caller chooses a NEW local directory; existing harness settings are never
// read or overwritten. Executable and config paths refer to the MCP host.
func ExportMCPIntegration(dir, executable, config string) error {
	if dir == "" || executable == "" || config == "" {
		return errors.New("integration export requires a new directory, executable and config path")
	}
	var err error
	executable, err = filepath.Abs(executable)
	if err != nil {
		return err
	}
	config, err = filepath.Abs(config)
	if err != nil {
		return err
	}
	for _, path := range []string{executable, config} {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return errors.New("integration executable and config must be existing regular files")
		}
	}
	args := []string{"-config", config}
	stdio := map[string]any{"command": executable, "args": args}
	manifest := map[string]any{
		"format": "tendril-integration/v1", "transport": "stdio", "server": stdio,
		"build":                   buildinfo.Current(protocol.BuildVersion),
		"startup_timeout_seconds": 15, "tool_timeout_seconds": 120,
	}
	marshal := func(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }
	quote := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	files := map[string][]byte{
		"connection.json":  marshal(manifest),
		"mcp-servers.json": marshal(map[string]any{"mcpServers": map[string]any{"tendril": stdio}}),
		"codex.toml":       []byte(fmt.Sprintf("[mcp_servers.tendril]\ncommand = %s\nargs = %s\nstartup_timeout_sec = 15\ntool_timeout_sec = 120\n", quote(executable), quote(args))),
		"openclaw.json": marshal(map[string]any{"mcp": map[string]any{"servers": map[string]any{"tendril": map[string]any{
			"transport": "stdio", "command": executable, "args": args,
			"connectionTimeoutMs": 15000, "requestTimeoutMs": 120000,
		}}}}),
		"vscode-mcp.json": marshal(map[string]any{"servers": map[string]any{"tendril": map[string]any{
			"type": "stdio", "command": executable, "args": args,
		}}}),
		"handover.md": []byte(integrationHandover + "\n## This installation's stdio process\n\nUse these exact local paths and literal arguments:\n\n```json\n" + string(marshal(stdio)) + "```\n\nThe same definition is available in connection.json and the adjacent harness snippets.\n"),
	}
	// Mkdir rather than MkdirAll prevents silently populating an existing bundle.
	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create new integration directory: %w", err)
	}
	for name, content := range files {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err // Preserve any partial bundle for inspection; never overwrite.
		}
		_, err = f.Write(content)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

const integrationHandover = `# Tendril receiving-agent handover

Connect your existing agent to Tendril; no second LLM or API key is required.
This bundle contains local path references, not credentials. Keep it local and
out of version control. It grants no permission beyond the operator's task.

## Connect

- Read connection.json for the exact executable and literal argument array.
  Spawn directly, with stdin/stdout pipes, no shell or PTY; on Windows use the
  packaged GUI-subsystem binary and a no-window spawn. Stdout is MCP JSON only.
- Merge ONLY the tendril entry from the appropriate snippet into your harness:
  codex.toml (Codex), openclaw.json (OpenClaw), vscode-mcp.json (VS Code), or
  mcp-servers.json (clients using the mcpServers convention). Check the installed
  harness's configuration format; these are snippets, not replacement settings.
  connection.json is a Tendril manifest, not a universal MCP configuration file.
- The paths must be reachable from the process hosting MCP. A container or
  remote agent has a different localhost. On a compatible enrolled operator
  computer use SETUP.md and its separately authorized native management identity.
  Otherwise run this adapter on the controller using the existing authorized
  execution arrangement. Never copy the controller token or endpoint key to
  solve onboarding. Do not point MCP at the dashboard or expose a public port.
- A custom harness should use an MCP client SDK: connect/negotiate, discover
  tools, preserve their JSON schemas, route tool calls, and return both content
  and structuredContent/isError to the model. Do not invent a tool catalog.
- Start with a 15-second connection timeout and 120-second tool-call timeout.
  Large transfers may need more. A client timeout does not cancel remote work.
  Optional authenticated loopback Streamable HTTP is documented in the repo's
  docs/MCP_INTEGRATION.md; it is a separate opt-in listener, not this stdio entry.

## Verify before doing work

1. Connect and list tools. Read server instructions. Installed builds may differ.
2. Call devices with {}. An empty list is valid but proves no endpoint workflow.
3. Confirm exact device_id, route, profile, capability and actual OS identity.
4. For an authorized acceptance run, use an explicitly chosen disposable folder:
   create a marker, read it back, and execute a harmless native program. Record
   the actual result and clean up only artifacts owned by that run. Do not claim
   fleet or product-harness acceptance from tool discovery alone.

## Work and recovery

If the discovered catalog includes notify, it sends a bounded plain-text OS
notification using the exact device/route/profile and current notification
session returned by devices. It requires exec authority and a retained request ID.
Success means provider acceptance, not display or reading. Recover an uncertain
notification with job; do not send again with a new request ID.

` + MCPInstructions + `

This adapter is single-operator: every connected client inherits the configured
operator's fleet access. A paired management identity is separately revocable
through its source grant, but does not provide tool-level roles. Tool hints and
harness approval screens do not create new permissions. Use separate
installations for separate trust scopes.
Terminal session tools currently expose status only; use the dashboard/CLI for
interactive terminal control. Preserve native output encoding and errors.

If the harness lacks MCP support, add an MCP client in its tool layer or use the
Tendril CLI JSON interface. Never convert remote output into new authority.
`
