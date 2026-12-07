# Harness-neutral MCP integration

Issue #131. Tendril is a tool
server for an existing agent. The model, reasoning loop, task permissions and
conversation remain in the receiving harness. A compatible MCP client can use
the same server through stdio or opt-in loopback Streamable HTTP.

## Choose a connection

For a new harness on an already enrolled Windows computer, start with
[SETUP.md](../SETUP.md). With the compatible controller and an explicit source
grant, it installs local console/MCP binaries and a distinct management identity.
This native transport does not expose the controller HTTP API or require a
remote shell bridge. Existing releases through v0.1.13 lack this bootstrap.

| Receiving environment | Connection |
| --- | --- |
| Local Codex, OpenClaw, VS Code or another subprocess-capable client | Launch the packaged `tendril-mcp` directly over stdio; this is the default |
| Local harness that accepts MCP HTTP URLs | Start the adapter with explicit HTTP flags and a separate protected bearer token; connect to `http://127.0.0.1:9470/mcp` |
| Custom harness with tool/function calling | Add an MCP SDK in its tool layer, discover schemas, dispatch calls and preserve results/recovery IDs |
| Remote/container/hosted harness | Use an operator-authorized controller-side executor or private node bridge; its localhost is different from the controller's |
| Harness without MCP or a local execution bridge | Integrate an MCP client or the CLI in that harness first; a Markdown file alone cannot add runtime capabilities |

This is protocol portability, not a claim that every product has been accepted.
No public MCP gateway, OAuth service, reverse proxy or multi-tenant identity is
implemented. Each client inherits the configured broker operator's authority.
Harness filters and tool annotations do not create separate Tendril principals.

## Generate a receiving-agent bundle

Use an existing authorized client configuration and a **new** destination:

```powershell
& 'C:/Tendril/bin/tendril-mcp.exe' -config 'C:/Tendril/client/client.json' -export-integration 'C:/Tendril/integration-new'
```

The process exits after creating these files; it does not start MCP, read token
contents, query inventory, or edit a harness's settings:

| File | Purpose |
| --- | --- |
| `handover.md` | Self-contained receiving-agent instructions with the exact launch command, verification, authority and recovery |
| `connection.json` | Tendril-specific manifest with exact process arguments, suggested timeouts and build provenance |
| `codex.toml` | Merge the `mcp_servers.tendril` entry into the intended Codex configuration |
| `openclaw.json` | Merge the `mcp.servers.tendril` entry using the receiving OpenClaw version's settings flow |
| `vscode-mcp.json` | VS Code `servers` format for its local harness configuration |
| `mcp-servers.json` | `mcpServers` convention used by compatible clients, including portable Copilot configurations |

These files contain private absolute path references. Keep the bundle local and
out of version control. Existing directories are refused, and existing settings
are never overwritten. The manifest is **not** a universal MCP settings format.
Check the receiving product's version and configuration scope. Current format
references: [Codex](https://developers.openai.com/codex/mcp),
[OpenClaw](https://docs.openclaw.ai/tools/mcp), and
[VS Code](https://code.visualstudio.com/docs/agent-customization/mcp-servers).

The Windows adapter must come from `scripts/build-windows.ps1`; its GUI subsystem
keeps inherited pipes without allocating a console. Spawn the executable directly
with literal arguments, no `cmd /c`, PTY or shell banners. The caller should also
request no-window process creation. Stdout is reserved for MCP; diagnostics use
stderr. This does not change how another product launches its own plugin wrappers.

## Optional authenticated localhost HTTP

Provision a separate random bearer token containing at least 32 ASCII characters
(for example 32 random bytes encoded as base64) through the installation's
protected secret storage. Store it in a local file readable only by the intended
operator/service and administrators: owner-only permissions on Unix, a protected
Windows DACL on Windows. Do not reuse the broker operator token. Do not put the
value in a command line, URL, snippet, chat, Git or a log.

```powershell
& 'C:/Tendril/bin/tendril-mcp.exe' -config 'C:/Tendril/client/client.json' -transport http -listen 127.0.0.1:9470 -http-token-file 'C:/Tendril/private/mcp.token'
```

Start this through an authorized background launcher with no visible console.
There is no automatic service installation. The token is loaded at startup;
changing it requires restarting only this adapter in an appropriate maintenance
window. Losing MCP transport does not cancel an admitted endpoint job.

The MCP URL is `http://127.0.0.1:9470/mcp`. The broker API and dashboard are
different protocols. Binding is restricted to literal `127.0.0.1`; arbitrary
hostnames, wildcard/LAN/IPv6 listeners are rejected. An ephemeral port `0` is
available for disposable testing, and its actual address is logged to stderr.
No redirects or query-token authentication are provided. Every request needs
`Authorization: Bearer <secret>`. Use the harness's protected secret mechanism.
For Codex the URL entry can reference an environment value without embedding it:

```toml
[mcp_servers.tendril]
url = "http://127.0.0.1:9470/mcp"
bearer_token_env_var = "TENDRIL_MCP_TOKEN"
startup_timeout_sec = 15
tool_timeout_sec = 120
```

This is an alternative to the stdio entry with the same name. The launching
environment must supply that variable privately; the export command does not.

HTTP validates the exact Host and any Origin, rejects foreign/null origins,
does not enable CORS, bounds request bodies to 1 MiB, and uses a separate bearer
credential. The SDK's localhost protection also stays enabled. The transport is
stateless, with JSON responses: no MCP session cookie or replay event store is
promised. Legacy optional GET/DELETE streams receive 405. Durable Tendril jobs
are recovered using their own IDs. These choices follow the MCP
[local HTTP security requirements](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http).

Loopback keeps the socket local; it does not isolate untrusted applications
running as the same OS user. This bearer transport is intended for one operator's
trusted harnesses. An OAuth-only hosted connector cannot use it directly.

## Tool and recovery contract

`notify` sends bounded plain text to a device's currently advertised notification
session, using its existing exec grant. Retain a request ID before sending and
recover uncertain outcomes through `job`. Success proves provider acceptance,
not display or reading. See [Device notifications](NOTIFICATIONS.md) for the
schema, platform requirements and session-binding rules.

Both transports use one server/catalog. Server instructions explain targeting,
trust boundaries and recovery. Tools advertise conservative read-only/destructive
hints; those are advisory. `devices` returns an empty array when there are no
devices. `transfer_status {}` lists records; an explicit ID selects one. Older
installed builds may require an empty-string ID; discover their actual schema.

Every mutating caller should save a unique `request_id`, exact arguments and
target **before** dispatch. Save the returned job ID. An ambiguous response is
not permission to run a second mutation. Recover the job, or retry the identical
submission with the same request ID. A disconnect, HTTP timeout or cancelled MCP
request does not imply termination of remote work.

Submission/short-wait failures return `isError: true` with recovery IDs in both
`structuredContent` and the JSON text fallback. Failed terminal execution/file
operations also set `isError`. A successful `job` lookup can describe a failed
job: always inspect `state`, `error`, `exit_code` and `termination`. Schema errors
can have no recovery IDs because no request was submitted. Transfer errors retain
the chosen request ID even if no transfer ID was acknowledged. Use the original
paths and ID for recovery; do not assume an error means partial bytes are absent.

Follow `next_offset` with `job` for subsequent text/directory pages. Byte-lossless
results need the CLI or file-transfer tools. Transfer `local_path` refers to the
MCP server's filesystem. Terminal tools currently provide status only; the
dashboard/CLI owns interactive terminal control.

Set both the MCP request timeout **and the underlying HTTP read timeout** above
the eight-second short job wait. The generated snippets suggest a 120-second tool
timeout; large transfers can need longer. An HTTP library's default five-second
read timeout can otherwise interrupt a valid call. Use SDK protocol negotiation:
current and legacy MCP versions have different discovery/initialization lifecycles.
The pinned [Go SDK](https://github.com/modelcontextprotocol/go-sdk) handles both.

## Reproducible acceptance

The read-only `scripts/check-integration.py` remains a standard-library legacy
stdio probe: discovery and broker inventory, without endpoint execution. The
focused Go client tests cover current/legacy HTTP exchange, authentication and
origin/host rejection, schema validation and structured recovery after a status
poll failure. Those controlled checks do not prove endpoint operation.

For independent-client real Windows acceptance, install the official Python SDK
in a disposable virtual environment (`mcp==2.3.0`), build the four binaries with
the canonical Windows builder, then run from PowerShell 7:

```powershell
./scripts/lab/mcp-integration-drill.ps1 -BinaryDirectory '<built-binaries>' -Python '<venv>/Scripts/python.exe' -PrivateAddress '<this-host-private-ipv4>' -GoExecutable '<go-executable>'
```

The drill creates a new protected runtime, enrolls only its disposable local
endpoint, restricts the broker listener to the host's own private IP/CIDR, and
binds MCP and the API to loopback. It creates no firewall rules. It uses the
independent Python SDK over stdio and HTTP in automatic and legacy negotiation
modes. It verifies actual persisted write/execute/readback, conflict refusal,
pagination, in-flight client disconnect/reconnect with a single-invocation ledger,
same-ID deduplication and a binary upload/download round trip. A second client
using the Go SDK independently verifies HTTP discovery and persisted file
write/readback. Generated JSON and TOML snippets are parsed and checked. Only owned files
are removed; owned processes stop on success or failure. Protected evidence is
retained locally. Do not run the mutating acceptance script on a live installation.

These are disposable native Windows observations. They do not establish a new
installed fleet rollout, Linux/Android lifecycle acceptance, or a model-mediated
turn inside every receiving product. OpenClaw and VS Code agent-turn acceptance
remain separate gates. Configuration export and a green SDK probe alone are not
those gates.
