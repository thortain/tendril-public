# Management bootstrap (#204)

The receiving-agent entry point is [SETUP.md](../SETUP.md). Windows setup installs
the desktop console and stdio MCP adapter from one package. It discovers the
controller's address, TLS name and pinned CA from the installed endpoint and
creates a separate management identity. There is no SSH bridge, copied controller
token, extra LLM or new inbound listener on the endpoint.

## Authorization and transport

Update the controller to a release supporting `tendril.v0.Management` first.
Existing endpoint identities work; no re-enrollment or endpoint binary change is
required for pairing. The controller's existing private device listener and
allowed CIDRs carry management gRPC. Its bearer HTTP API remains loopback-only.
The native client accepts only private IPv4 or loopback destinations and
verifies the pinned CA and TLS server name, with TLS 1.3. It ignores IPv6
link-local answers when the same lookup provides a usable private IPv4 or
loopback address; it never dials those link-local addresses. Any other
disallowed answer rejects the entire lookup before connecting, even if private
addresses are also present.

If setup reports `CONTROLLER_LINKLOCAL_ONLY`, configure the controller hostname
to resolve to an authorized private IPv4 or loopback address. If it reports
`CONTROLLER_ADDRESS_REJECTED`, inspect the hostname's resolved addresses and
remove or correct disallowed answers. The CLI identifies the rejected address;
the setup script emits a sanitized explanation. Windows can return addresses
from local name-resolution mechanisms as well as DNS, so a DNS query alone may
not show the complete answer. These checks do not require disabling IPv6 or
multicast resolution. Preserve the configured TLS server name and pinned CA.

An already authorized local controller operator grants management pairing for
an exact enrolled device/route/key:

```text
tendril devices -config <controller-client.json>
tendril management grant -config <controller-client.json> -device <exact-id> -route <exact-route> -expected-key <public_key_sha256-from-devices> -enable
```

This explicitly grants the administrators who can read that endpoint key the
ability to create **full fleet operator** identities. It is not a per-device or
read-only role, and should be enabled only for intended operator computers.
Enrollment and execution grants do not imply this permission. The management
API cannot issue this grant itself; only the existing local operator API can.
Existing machine-admin execution on the controller is already equivalent to
controller administration; this does not claim to isolate an administrator from
their own machine's credentials.

Pairing authenticates the current endpoint key and enrollment generation, then
signs an independent locally generated Ed25519 management key. Repeating the
same pending CSR recovers the same durable identity. State is protected for the
current user, SYSTEM and Administrators on Windows, and owner-only on Unix.
The endpoint key is never saved into user management state. Successful repeat
setup works with management credentials alone.

The certificate lasts three months and renews during its last 30 days when the
operator makes a request. Renewal validates the current grant and persists the
new certificate before dispatch. An operator absent beyond expiry must repeat
authorized pairing. Per-request channels avoid closing another request during
renewal. They favor simple credential lifecycle handling over connection reuse;
large-transfer throughput over this new transport has not been benchmarked.

Disable the source grant with the same `management grant` command and omit
`-enable`. Each subsequent API admission and renewal checks the durable grant,
source revocation, key and enrollment generation, even on an established TLS
connection. Disabling then enabling creates a new grant; old management
credentials stay revoked. Re-enrolling the source endpoint also requires a new
grant. Requests already admitted can finish; revocation does not undo execution
or retract bytes already returned. Individual operator roles and per-key
revocation UI are future work; disable the source grant to revoke all its keys.

API requests retain existing request IDs, device/profile/capability checks,
pagination and chunked transfers. There is no automatic retry of a mutation.
The transport bounds a single API body at the existing 2 MiB size; this is not a
limit on queued jobs, total file count or streamed transfer size.

## Windows setup

Requirements: an enrolled local endpoint, authorized source grant, compatible
controller, reviewed management package, PowerShell 7, WebView2 runtime and the
selected harness. The package contains its .NET runtime. Use official installers
for absent prerequisites; do not force a reboot or alter network security.

```powershell
pwsh -NoProfile -File .\Setup-Management.ps1
# Other harnesses receive an integration bundle instead of automatic registration:
pwsh -NoProfile -File .\Setup-Management.ps1 -Harness Bundle
```

The script follows the installed `TendrilEndpoint` service's `-config` argument,
including a supervisor's `endpoint_config`; it never evaluates that command line.
If no service exists, it checks the conventional ProgramData endpoint config.
Use `-EndpointConfig <absolute-file>` for a deliberately selected nonstandard
installation. Ambiguous/malformed discovery fails instead of scanning disks.

State defaults to `%LOCALAPPDATA%\Tendril\Operator`. Console files and settings
retain the existing per-user desktop install locations. `-NoShortcuts` and
`-NoRegistration` support managed deployments and disposable package drills.
These flags do not change the credential location or permissions.

Initial key access may require approved elevation for the same Windows user.
New credential files explicitly name that user as owner at exclusive creation,
even when an elevated token defaults file ownership to Administrators. Creation
is relative to the held private directory and supplies its restricted ACL before
any key bytes are written. Existing files still undergo strict owner/ACL checks;
setup does not take ownership of unexpected state.
Do not run under a different administrator account and hand its private state
to the intended operator. Permission denial is a setup prerequisite, not a
reason to weaken ACLs. Existing private state with unexpected permissions is
refused; corrupt state is preserved for inspection.

Repeat installation verifies installed file hashes and reuses the identity and
Codex entry. It does not overwrite a changed executable. A partially copied
application directory without its install record is refused for inspection;
credential pairing itself resumes from the saved CSR. The installer does not
stop a running console or change services, firewall rules or antivirus settings.

`management verify` starts the packaged MCP through hidden pipes, initializes
it, lists tools and calls `devices`. Only a bounded status receipt is emitted.
An offline local endpoint remains explicitly offline. Codex registration uses
`codex mcp add` followed by `mcp get`; unrelated settings remain under Codex's
parser. The running harness may require its supported MCP reconnect or a new
conversation; do not report a restart as having happened without evidence.

## Development and verification

Build the desktop package with `desktop/build.ps1` (which now includes MCP and
setup), then run `desktop/tests/setup-tests.ps1` with an installed Codex CLI.
That test isolates `CODEX_HOME` and checks real configuration merging and repeat
registration. Set `TENDRIL_MANAGEMENT_PACKAGE` to the absolute package directory
and run `go test ./internal/broker -run ManagementPackagedBootstrap` for the
disposable Windows package/install/MCP/repeat drill. Use the environment's
approved quiet test wrapper where required. Normal Go tests cover real TLS,
unauthorized pairing, wrong keys, source revocation/re-enrollment, renewal,
persistent authorization and a real endpoint command/result with retained IDs.

Source and disposable acceptance do not establish deployment to an existing
controller, console WebView behavior on another machine or a fresh receiving
harness's agent turn. Existing releases through v0.1.13 lack this bootstrap.
The desktop is still an unsigned preview package; local SHA checks are integrity
checks, not an Authenticode signing claim. Publish only through the reviewed
release process and preserve the established signed component update path.

The v0.1.14 controller supports this transport. Management preview.205 has an
initial elevated-pairing ownership defect; use a reviewed preview.207 or newer
package containing the explicit new-file owner fix. Native component updates and
management-package releases have separate version numbers.
