# Set up Tendril management

Paste this into Codex or another agent harness on an enrolled Windows computer:

> Set up Tendril Management on this computer using this repository's SETUP.md.
> Discover the controller from the installed local Tendril agent, install the
> desktop console and MCP adapter, register Tendril in this harness, and verify
> the connection. Preserve other settings and enrolled identities. Report local
> agent health separately. No reboots, paid services or public network exposure.

## Instructions for the receiving agent

1. Read [Management bootstrap](docs/MANAGEMENT_BOOTSTRAP.md). Inspect the local
   `TendrilEndpoint` service and its configuration argument. A supervisor config
   points to the endpoint config. Read only the required fields; never print
   configuration, credentials, private keys or launcher URLs.
2. Obtain a reviewed release's Windows management package from this repository
   through the user's existing GitHub authentication. It must advertise
   `native-management-bootstrap-v1` in `package.json`. Pin the selected release
   and verify its published artifact digest before unpacking to a local directory.
   Package hashes verify file integrity, not publisher identity. Do not execute
   an arbitrary asset or silently select an unreviewed PR build.
   Use management preview.207 or newer: preview.205 cannot complete initial
   pairing when Windows assigns new files to the elevated token's group owner.
3. Run the package's `Setup-Management.ps1` using PowerShell 7, ordinary pipes and
   a hidden child process. On Codex use the default `-Harness Codex`; pass the
   installed Codex executable if it is absent from PATH. The script discovers
   the endpoint, pairs a distinct operator identity, installs the console/MCP,
   verifies MCP discovery and registers only Tendril using Codex's own CLI.
   Run as the intended Windows user. Initial pairing needs access to the
   protected local endpoint key; use an approved elevation for that same user
   if needed. Never copy the endpoint key or another user's management state.
4. If the controller returns `MANAGEMENT_NOT_AUTHORIZED`, arrange the one-time
   grant described in the guide through an already authorized controller
   operator. Endpoint enrollment alone does not grant fleet administration.
   A missing management RPC means the controller needs the compatible release
   through its established update path. Do not bypass this with SSH, a shared
   operator token, a new listener or weakened permissions.
5. Reconnect the harness's MCP connection using its supported control. A newly
   written config may not hot-load into the current conversation. Verify the
   actual harness can list tools and call `devices`; do not claim this from the
   standalone setup probe alone. Open the installed console and verify its
   inventory. Distinguish management connectivity from a stopped/offline local
   endpoint; report any missing/quarantined binary and do not create antivirus
   exclusions or restore quarantined files as part of onboarding.
6. If the local endpoint is online and execution is authorized, run one harmless
   identity command using its exact device ID, route and profile. Retain its
   request ID and recover an uncertain result instead of resubmitting. Report
   the installed console, management verification and any remaining limitation.

For another harness, use `-Harness Bundle` and merge only the Tendril entry from
the generated integration bundle using that harness's supported configuration
mechanism. No provider account or extra LLM is part of Tendril.

**Availability:** tracked in #204.
The controller requires v0.1.14 or newer; earlier releases do not supply native
management pairing. Initial elevated setup also requires a reviewed management
preview.207 or newer package. Stop at either missing prerequisite.
