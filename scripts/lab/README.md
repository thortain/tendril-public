# Local installation helpers

These are explicit operator helpers for a private Tendril deployment. They run
on the selected target and do not discover hosts, fetch credentials, or establish
remote access. Transfer binaries and protected configuration through an
authenticated route appropriate to your environment. Never put private keys,
enrollment tickets, credentials, or live output in the repository.

## MCP receiving-harness acceptance

`mcp-integration-drill.ps1` creates and stops a disposable native Windows runtime
for the independent Python and Go SDK clients. It exercises stdio and authenticated
loopback HTTP, current/legacy MCP negotiation, actual file/command/transfer work,
and recovery of an in-flight job without replay. It is not an installed upgrade.
See [MCP integration](../../docs/MCP_INTEGRATION.md#reproducible-acceptance) for
dependencies, exact parameters, trust boundaries and evidence limits.

## Device details browser acceptance

Build GUI-subsystem Windows companions with `scripts/build-windows.ps1`, then run
the following in PowerShell 7 with an existing local Playwright/Chromium installation:

```powershell
./scripts/lab/device-details-drill.ps1 `
  -BinaryDirectory '<absolute candidate binary directory>' `
  -PrivateAddress '<this controller private IPv4 address>' `
  -PlaywrightModule '<absolute Playwright module directory>' `
  -Chromium '<absolute Chromium executable path>'
```

The drill creates a fresh protected runtime, enrollment and primary/read-only/
offline/revoked fixtures. Its dashboard and client API are loopback-only; the device
listener permits only the selected controller private address. It runs the real
browser diagnostic/uncertain-reply/settings workflow at desktop and mobile widths,
then stops only its owned process objects. It leaves protected local evidence and
credentials for inspection, never a deployment or public listener. The browser
guard permits only diagnostic actions; supported power confirmation is a controlled
UI preview and cannot dispatch a destructive command. Wake setting persistence is
tested without waking hardware; the Go dashboard check observes magic-packet bytes
through an isolated UDP receiver. Screenshots/job results can contain private host
information and must not be committed or shared without review.

## Windows services

Run service helpers from an elevated PowerShell session. The default runtime
root is `Tendril` beneath CommonApplicationData. Override it with `-RuntimeRoot`;
`-ExpectedComputerName` provides an optional target identity check. Paths must
be absolute local paths without reparse points.

- `install-controller-host.ps1 -BindAddress <private-interface-address> -AllowedSubnet <private-CIDR>` expects staged `bin/tendril-host.exe`, initialized
  `host/host.json`, and protected state. Configuration must match the supplied
  interface, source subnet and ports. Defaults are private endpoint TCP 9443 and
  loopback client API TCP 9444. It runs `TendrilHost` as LocalService, restricts
  runtime ACLs, and creates an exact-program/interface/private-subnet firewall
  rule. Public source ranges and nonlocal bind addresses are rejected.
- `install-windows-endpoint.ps1` expects `tendril-endpoint.exe` and `endpoint.json`
  beneath the runtime root. `-ConfigPath` selects another file inside it.
  `TendrilEndpoint` runs as SYSTEM, granting the endpoint its intended
  administrative OS identity. It opens no listener.
- `uninstall-controller-host.ps1`, `uninstall-windows-endpoint.ps1` and
  `uninstall-adb-task.ps1` remove only the selected owned service/firewall
  rule/task. State is retained by default; explicit `-RemoveState` ends that
  installation's enrollment. The user endpoint/ADB uninstallers require the
  root task folder, expected task name, selected account SID, interactive
  limited principal, and exact generated executable/config/working-directory
  action or supported legacy wrapper. A same-named task outside that contract
  is refused. Exact process inspection and confirmed stop precede unregister
  or file removal; inspection errors cannot mean absence.
  `task-ownership-test.ps1` checks contract variants. The separate native
  `task-ownership-drill.ps1 -GoExe <go.exe>` creates disposable GUI tasks,
  observes real stop/unregister and preserves a same-binary foreign-config
  task. It does not install an endpoint or prove a later logon cycle.
- `update-controller-host.ps1 -SourceBinary <absolute-path>` and
  `update-windows-endpoint.ps1 -SourceBinary <absolute-path>` check the existing
  service executable/configuration, stop only that service, retain the previous
  executable, verify the replacement hash, and start it again. They preserve
  enrollment, configuration and journals and attempt binary rollback on failure.
  With `-Envelope <file> -PubKey <file>` (and `tendril.exe` staged beside the
  candidate) they first run the signed-manifest gate and refuse to touch the
  service when the candidate is not admitted.

Protect staging directories before writing secrets. Installer ACL changes are
not a substitute for secure staging. Verify the real broker connection and a
scoped job after installation or update. Inspect active work before stopping an
endpoint. These helpers do not reboot the host or change unrelated services.

## Native Windows broker startup

`broker-startup-drill.ps1` creates only a uniquely named disposable LocalService
service. Build its host with `-ldflags "-H=windowsgui -X
main.serviceName=TendrilHostTest-<32 hexadecimal characters>"` and pass that same
name, a local private IPv4 address, the CLI and an evidence result path. Run the
script elevated. It tests a busy loopback API, retained native failure reason,
release of the partial private listener, SCM recovery policy readback and any
observed automatic recovery, authenticated discovery after startup, exact listener
addresses, and clean operator stop. It removes its service and preserves protected
scratch evidence. It never reboots or changes an installed service/firewall.

## Broker snapshots

- `install-host-backup-task.ps1 [-AtTime HH:MM] [-Keep N]` registers the daily
  `Tendril Host Backup` task under SYSTEM. `uninstall-host-backup-task.ps1`
  removes the task and wrapper while retaining snapshots as operator data.
- `install-host-backup-timer.sh -bin BINARY -config CONFIG -snapshots DIR`
  installs the systemd equivalent. `--test-interval SECONDS` is for rehearsal
  only. Its uninstall helper retains snapshots. `backup-host.sh` and
  `backup-host.ps1` are the timer-invoked bodies and can be run manually.

## Linux endpoint

Run as root on the intended systemd host:

```sh
sudo bash scripts/lab/install-linux-endpoint.sh BINARY CONFIG
sudo bash scripts/lab/update-linux-endpoint.sh NEW_BINARY [INSTALL_DIR] [--envelope FILE --pubkey FILE [--tendril-cli PATH]] [--verify [DEVICE_ID]]
sudo bash scripts/lab/uninstall-linux-endpoint.sh [--remove-state]
```

With `--verify`, after the swap the helper watches the unit journal for the endpoint's
`registered with broker` line for up to 30 s; if the new binary never re-registers, the
previous binary is restored and its own re-registration is verified too (independent
recovery). The Windows equivalent passes `-VerifyConfig <client.json> -VerifyDevice <name>`
to `update-windows-endpoint.ps1` and checks the controller device list instead.

`uninstall-linux-endpoint.sh` disables and removes the unit and binary, keeping the
state directory unless `--remove-state` is given explicitly.

Installation accepts optional `INSTALL_DIR`, `STATE_DIR`, and `SERVICE_USER`
arguments, defaulting to `/opt/tendril`, `/var/lib/tendril`, and `root`. Ensure
the selected account can read the staged CA, config and enrollment files and
write its state directory; adjust their owners before starting the service.
The config's paths must already match the final installation. Root is an
intentional administrative execution identity; select a dedicated account for
lower OS privileges. Custom paths must be canonical absolute paths without
symlinks, whitespace or systemd specifiers.

The update helper accepts an optional `INSTALL_DIR` and verifies that the
existing `tendril-endpoint.service` uses its executable. It keeps a prior binary
under `history` and preserves endpoint state. Check actual reconnection and
recovery after updating; these helpers are not signed automatic updaters.

## Running the drills in CI

Eighteen of these drills - execution-semantics, security-boundaries,
dashboard-api, restore-fencing, mcp-stdio, identity-lifecycle,
job-crash-boundary, cancellation, files-transfer, jobs-history, retention-sweep,
terminal-sessions, offline-queue, transfer-resume, termux-uninstall-selector,
update-release-chain, update-live-swap and update-rollback - run automatically on every
push and PR via the CI `lab-drills` job on Ubuntu: the runner's own RFC1918
address is passed through `TENDRIL_DRILL_IP`/`TENDRIL_DRILL_CIDR`, so the
single-host rehearsals guard the product and themselves.

Those lanes run on pull requests, branch pushes and explicit dispatch; a push to the default branch is the one
case where they do not - the drill job is conditioned off `refs/heads/main`, and on that branch the hosted Linux job
is reduced to Windows because trusted main Linux runs in the private control repository. A green default-branch run
does not by itself show that the drills ran: read the job list (`gh run view <id> --json jobs`) when it matters. The suite is also checked for self-consistency before any drill runs: `scripts/lab/inventory-check.sh` compares the drill scripts in the tree with the CI loop list, the names in this paragraph and the spelled-out count in the backlog, and fails by naming which description disagrees. It reports only - it never rewrites a list, because a gate that silently re-syncs them destroys the evidence that a drill was added or removed deliberately.

 The remaining scripts stay dev-host/pilot territory: the install/task/tray
helpers touch installed services, and the PowerShell drill runs its
PosixSmoke choreography lane on the runner via pwsh while its Windows
quoting/icacls rows stay Windows-only. The three signed-update drills join
the runner lane now that they are portability-clean (python-hashed
manifests instead of macOS `shasum`, owned PIDs, free ports) - the
UPDATE-01 gate chain and the apply-go-bad-recover rehearsal are now
CI-protected against every push, not only dev-host memory. The
`lab-hygiene-selftest.sh` runs first, before any drill, so a containment
regression fails the lane before anything else can. All of these lanes
assert truthfully (N2): rejections demand the exact machine token plus a
non-zero exit, crash-contract breaks are fatal rather than "recorded as
is", and a "rejection" against a downed endpoint fails as vacuous.
Bring-up on the runner surfaced three macOS-hidden
portability traps now fixed repo-wide: GNU `mktemp -t` templates, GNU `stat -f`
statting the filesystem rather than the file, and Linux truncating process
`comm` to 15 characters.

The Windows lane also checks quiet executable packaging, task ownership and the unsigned Android companion build.

## Containment model (N1)

All drills source `lab-common.sh`: cleanup targets ONLY the PIDs this run
spawned (never `pkill` by name or path - patterns reach other checkouts and
installed services); scratch allocation is verified at every step and
rejected inside the checkout; listener addresses come from `TENDRIL_DRILL_IP`
or this machine's own private interface, never a baked-in personal address;
ports are selected while allocation sockets remain held to avoid duplicate
picks within one allocation; another process can still claim a port before
the broker binds, so startup must succeed before a drill proceeds. `lab-hygiene-selftest.sh` proves the contract:
sentinel processes deliberately matching the old kill patterns, and a
pre-existing drill-shaped file, survive both a successful and a forced-
failure drill run, while the run's own children are gone either way. The
PowerShell release drill likewise creates an exclusively owned `lab-run-*`
child scratch and removes only that, never a caller-supplied existing
directory. Processes orphaned by `kill -9` of the drill itself linger by
design (traps cannot run) and are left for the operator, not hunted.

## Security-boundaries drill

`security-boundaries-drill.sh` rehearses #4's synthetic-identity matrix on
a dev-host broker: listeners verified via `lsof` as loopback-only API plus
the private lab bind with no wildcard; anonymous API calls refused with HTTP 401 only after an authenticated control call proves the endpoint is reachable first (a refused socket is not a rejection);
unknown device ids, ungranted capabilities and ungranted execution profiles
all refused with the same uniform 403 `PERMISSION_DENIED` (the broker
deliberately does not distinguish "no such device" from "not yours" - no
existence leak); a CLAIMED enrollment ticket cannot re-admit a second
endpoint (`enrollment already used`); and the storage-permission evidence
line is asserted, not just observed: state directory 0700, every key,
token and config 0600, consumed token files deleted after enrollment, and
the job/registry SQLite files (including WAL sidecars) themselves 0600
rather than merely inside a private directory. Windows service identity and
firewall scope for the real broker stay pilot-host evidence.

## Execution-semantics drill, PowerShell side

`execution-semantics-drill.ps1` exercises the native Windows execution
matrix using disposable broker/endpoint processes. The deadline case runs
a real parent and child, records their process IDs and start times, then
requires both identities absent and the child's heartbeat stable after
termination. A missing marker or `timed_out` label alone cannot pass.

The drill also checks literal arguments, native failure/permission results,
raw output bytes and truncation. Use a private `-ListenIP` for the device
listener; the API is loopback-only. Child processes are launched hidden and
cleanup uses only this run's recorded process objects. It creates an owned
child scratch directory rather than deleting the caller's directory.

`-PosixSmoke` exercises request/poll/assertion choreography on Unix. It does
not exercise Windows command parsing, ACLs or Job Objects. The native Windows
run and its limits are recorded in the integration review.

## MCP stdio drill

`mcp-stdio-drill.sh` drives the real `tendril-mcp` binary over its real
stdio transport with raw JSON-RPC - no LLM anywhere - to capture the
protocol-level half of LOOP-01: initialize/initialized handshake
negotiation, the full 12-tool surface via `tools/list`, `devices`
reporting identity/route/connectivity, `exec` returning durable job
handles with device/profile/identity, bounded output cursors (exactly
4096-byte windows with `next_offset`), Unicode file write/read-back
round-trip, `mode=create` over an existing path reporting a **durable
failed job** (`file exists`) rather than a transport error - and
crucially a SECOND, independent `tendril-mcp` process fetching and
paginating the job started in the first, which is what "status outlives
the call" means in practice. Authoring lessons it encodes: the stdio
server exits on stdin EOF, so a driver must wait for responses rather
than fire-and-close; file-tool paths must be absolute; and tool errors
are job states, not JSON-RPC errors. This complements but cannot replace
the native Codex/MCP session captures, which stay the acceptance act.

## Execution-semantics drill

`execution-semantics-drill.sh` verifies what an exec job actually guarantees
on a POSIX endpoint host (run it on macOS dev hosts, Ubuntu, or Termux as-is;
the Windows row needs the same cases through the Windows endpoint): literal
Unicode/metacharacter argv written byte-exact to disk (hash verified both on
the returned bytes and the endpoint's filesystem), nonzero exit carried
verbatim (`failed`, `exit_code`, stderr), unavailable interpreter and
permission denial surfaced as the OS reports them, invalid-UTF-8 bytes
round-tripping exactly with `encoding: raw-bytes`, output bounded at exactly
262144 captured bytes with `truncated: true`, and a real deadline producing
`timed_out` with the termination mode recorded. It starts its own disposable
lab and asserts against the implemented contract verbatim — including the
honest note that process-group scope excludes descendants that create their
own session.

## Dashboard API drill

`dashboard-api-drill.sh` rehearses #18's protocol-level security and
persistence claims against the real embedded-assets dashboard binary:
lsof-verified loopback-only listener; foreign `Host` refused 403 before any
authentication; anonymous API 401; the launcher key provisioned 0600 in the
dashboard state dir; Bearer launch yielding a one-use `#connect=` code whose
second redemption is refused; cookie+CSRF session with state-changing calls
refused (403) absent `X-Tendril-CSRF`; a full protocol `Request` submit
through the proxy ending `succeeded` with decodable output; the recent-jobs
list byte-identical across reloads (broker-backed, not browser state); CSP
and `X-Frame-Options` on the static shell; and no operator-token or
launcher-key bytes reflected in any API body. Two contract details the
drill had to learn the hard way are noted in the script: `/api/launch` must
carry NO Origin (the no-browser-context rule is what keeps a web page from
riding the launcher path) while browser-ish POSTs require Origin, and the
submit body is a full `protocol.Request` (version, request_id, operation
included). Browser visuals and real-target matrices remain the acceptance
act.

## Restore-fencing drill

`restore-fencing-drill.sh` restores one snapshot into two fresh directories.
The original and both restored brokers share the CA but have distinct broker
IDs. The endpoint must refuse an unselected restored authority. After an
explicit operator selection, it must persist the binding and reconnect with
the temporary override removed. The other copy must report the exact route
offline and refuse submission with 409 `DEVICE_OFFLINE`.

The drill checks retained pre-snapshot history in both copies and recovers
post-snapshot history from the authenticated endpoint journal under its
original job ID. Resubmission must return the retained result with one
invocation in the command's ledger. A later deliberate authority transition
must leave the abandoned copy offline. This is explicit operator selection,
not automatic failover or distributed consensus. The per-state-directory
lock is covered separately; this drill does not repeat that check.

## Identity-lifecycle drill

`identity-lifecycle-drill.sh` rehearses #14's procedures end-to-end on a dev
host with a disposable lab: backup a live broker mid-job, restore it into a
fresh state directory with a new broker ID, observe refusal, then explicitly
select that authority and remove the override after its binding is persisted.
The same device identity must reconnect and the in-flight job must show
exactly one invocation across the restore (an unknown result stays unknown).
Revoke while connected (observe the stream close and the exact route offline;
the revoked endpoint is refused reconnection despite an otherwise
valid certificate, and its in-flight job is reconciled — not silently lost);
then re-enroll explicitly under the SAME logical device id and run work
again. Two operator-relevant behaviors surfaced while building it and are
part of the drill's notes: enrollment consumes its token — the endpoint
deletes the token file and drops the `token_file` reference from its config,
and a consumed `enrollment.csr` persists — so re-enrollment means a new
ticket for the existing `device_id`, a re-staged token, the reference
re-attached, and cert/key/CSR cleared. Certificate *expiry* itself is not
lab-drillable (leaf validity is fixed at three months, renewal window 30
days); the script prints that and the two-broker-conflict limitation honestly
at the end. The readiness probe uses the tendril CLI rather than curl: the
broker's Ed25519 leaf is not negotiable by every system TLS stack (macOS curl
fails its handshake), which is worth knowing before scripting any probe.

## Files and transfer drill

`files-transfer-drill.sh` rehearses the file adapter and chunked transfers
against a live endpoint (#5 adapters, #9 conflict-aware writes). Byte
fidelity is proven, not assumed: a binary blob containing NUL and CR/LF
bytes is written and read back with matching SHA256 (raw bytes, never UTF-8
munging). Compare-and-swap writes are pinned in both directions - a replace
carrying the *true* current hash rewrites the file, one carrying a *wrong*
hash fails with the exact `FILE_CONFLICT: content changed`, and replacing a
file that vanished refuses with `FILE_CONFLICT: expected content absent`
instead of blindly creating it. The rejection **classes** are part of the
contract: malformed or misplaced `expected_sha256` and unknown write modes
die at protocol validation (submit-time 400), while endpoint-side conflicts
surface as failed jobs with preserved tokens - and create-over-existing
stays a **native OS error** ("file exists"), not a invented conflict token.
The endpoint's own `UNSUPPORTED_WRITE_MODE` default is documented as
defense-in-depth the public API never reaches. Transfers then repeat the
same guarantees end-to-end: upload lands byte-identical, create-over-existing
refuses natively, replace enforces the same precondition, and download
round-trips to a matching SHA256 on disk. Transfer **listing** is rehearsed over the records those steps leave
behind: device/route/direction/state filters, an aggregate that must equal its
own count, global counts that neither filtering nor paging rewrites, and
near-miss tokens refused instead of ignored. What the drill cannot produce is
stated rather than hidden: nothing in a CI run is old enough to be an expired
transfer (expiry is fixed at open+24h), so `attention` is asserted to be empty
here and the expiry reading that moves dead work out of `active` is pinned by
unit tests instead.

## Terminal sessions drill

`terminal-sessions-drill.sh` drives a real POSIX PTY through the authenticated
broker API and CLI. It checks executed output, reported geometry, explicit-close
process cleanup, capability/offline refusal, capacity accounting and refusal,
output shedding without loss of subsequent execution, operator close, and CLI
loss reporting. Idle cleanup uses a five-second fixture bound and independently
checks that the recorded shell and background job have exited without requiring
another session to open. Completion is then polled with its idle reason intact.

Closed entries retain their slot until completion is drained or expires;
closing entries remain visible while termination is pending. Full output queues,
unsent-close retry and ordered terminal status also have focused broker coverage.
The process inspectors fail on inspection errors instead of treating them as
absence. Windows ConPTY has separate native checks; this POSIX drill is not a
Windows desktop or future-boot acceptance claim.

## Offline-queue and admission drill

`offline-queue-drill.sh` pins the offline-queue rules (#8), the durability of
**queued** work across a broker restart (#7), and capability admission (#4)
against live components. Four windows: an offline submit without the queue
flag is refused with the exact 409 `DEVICE_OFFLINE` and zero invocations;
queued work submitted while the endpoint is down **survives a full broker
restart** and runs exactly once under the same job id when the endpoint
reconnects (no double dispatch); a queue TTL that elapses while offline is a
**provable no-op** - the endpoint's durable ledger closes the redispatched job
`expired` with `DEADLINE_EXPIRED: execution did not start` and zero
invocations, never silently late; and an exec request to a known-offline
files.read-only device is refused with the exact `PERMISSION_DENIED`, proving
capability grants are enforced **before** reachability. One discovery while
authoring it: an enrolled device only enters the device view after its
certificate is issued on first connect, so the drill briefly connects that
device and takes it back offline.

## Transfer resume drill

`transfer-resume-drill.sh` pins the resumable-transfer contract (#9) and part
of broker-state durability (#14) against a live endpoint. Upload windows:
killing the CLI mid-stream leaves the transfer staged at a strictly partial
offset with the destination path **not visible**; the broker is then hard-killed
and restarted, where the documented lazy offset flush legitimately rolls the
persisted offset back to the last durable value - the invariant pinned is that
it never runs **ahead** of what was acknowledged (ahead would mean invented
bytes) and the transfer is never lost; re-running the CLI with the same
request id must then resume across that replayed window and land **byte-exact**.
Download windows: an interrupted download keeps its staged bytes in a
`.tendril-part` file while the final path stays absent (rename happens only on
success); a download with **no request id** refuses with the explicit
partial-exists message - the request id is the resume handle; and the same
request id resumes to a byte-exact file with the part file renamed away.
Timing windows (kill too early/late) are labelled and retried; offset running
ahead, a visible partial at the final path, and hash mismatches are fatal
invariants.


## Termux uninstall selector drill

`termux-uninstall-selector-drill.sh` runs the Android uninstaller against
native Linux fixture processes and disposable homes. It checks exact,
regex-escaped full commands for both the endpoint and native `tendril-tray`
companion. Sibling homes, longer config paths, the same command embedded as
a data argument and a different tray status path must remain untouched.

Both selected processes must be confirmed absent after TERM before any
binary, launcher or Boot entry is removed. A stubborn endpoint or tray,
missing inspector, inspector error or invalid home path fails closed and
preserves files. There is no forced-kill escalation in the uninstaller.
Runtime keys, journal and dashboard state remain by default;
`--remove-state` explicitly ends the installation's enrollment.

These Linux fixtures establish script/selector behavior. They do not
establish real Termux uninstall or reboot acceptance; see the integration
review and the separately recorded Android pilot observations.

## Cancellation drill

`cancellation-drill.sh` pins the product rule that **cancellation is a request
until termination is observed**, on a live endpoint. Three windows: cancel
mid-run must close `cancelled` with exactly one invocation, a completion
marker that stays absent, a terminal record reporting *observed stopped* (not
*unconfirmed*), and an **independent OS-level confirmation** that the whole
process group died - the command backgrounds its own `sleep` so the
grandchild's pid can be watched (POSIX termination is a process-group
SIGKILL: no graceful-signal grace is promised on this platform, Windows uses
job objects, and the drill says so). Cancel before launch must be a provable
no-op: `cancelled` with zero invocations and zero side effects, while the
lead job runs on unaffected. At the API boundary, cancelling a terminal job is
an idempotent 200 with the state unchanged (not an invented 409), and
cancelling an unknown id refuses with the same mapped `job not found` as the
GET path - a regression guard against the raw storage-driver error the cancel
handler used to leak.

## Job crash-boundary drill

The three crash windows are separated from their verdicts exactly
(N2): a duplicate execution, a rerun of an accepted-never-spawned job, or
a lost retained output is FATAL (`DRILL-FAIL (invariant, not timing)`) -
re-running a window cannot paper over a broken contract - while "the
runner beat us to the crash" stays an explicitly labelled retryable
timing miss. Each window must be cleanly observed at least once to pass;
coverage lines say which.
`job-crash-boundary-drill.sh` rehearses the JOB-03 crash windows repeatably on
a dev host with a disposable lab: a shell job with a **spawn ledger** (an
invocation counter written by the command itself) plus marker files, the
endpoint SIGKILLed in each window, and the lab's own binaries restarting the
endpoint. Observed, asserted contract per window:

- **accepted, never spawned** (a queued second job wedged behind an in-flight
  one, so "pre-spawn" holds by construction): crash fails it closed with
  `RESTART_BEFORE_LAUNCH: execution was not started` and **zero** invocations —
  no side effects, provably safe; the endpoint does *not* silently resume
  queued work across restarts.
- **crash mid-run**: closes `outcome_unknown` (`ENDPOINT_RESTART: prior
  execution outcome cannot be established`), spawn ledger stays at one — the
  endpoint never re-invokes, even though the orphaned command child outlives
  the crash (OS reality, not re-execution).
- **crash after the command exited, before broker acknowledgement**: the
  terminal record replays on reconnect — job ends `succeeded` with retained
  output, one invocation.

The drill classifies honestly (a mistimed attempt is reported as the window it
landed in, never re-labelled) and exits 0 only when all three windows were
observed. Scratch lives under the system temp and is left in place for
inspection; remove it manually or set `TENDRIL_DRILL_DIR`. Endpoint-crash
windows only — broker-restart windows remain drilled separately.

## Update rollback drill

`update-rollback-drill.sh` rehearses #13's "a signed broken candidate
recovers to a working prior version without relying on the candidate
process" at the shared-core level: a candidate that PASSES every gate
(signature, hash, even the version probe) but dies the moment it is really
run gets applied, the device view honestly shows OFFLINE with no fake
registration, and recovery restores the prior version through the same
swap core plus the retained backup - same device id, original announced
version back in the broker's device view, job history and spawn ledger
untouched (recovery never re-executes). Building it caught a real trap in
the swap core: pointing `-staged` at the swap's own backup slot clobbered
the retained backup mid-move and left the target missing. The core now
refuses that collision before any rename (`TestSwapRefusesBackupSlotCollision`),
and the drill performs the operator-correct move - copy the backup to a
fresh name, swap that.

## Live update-swap drill

`update-live-swap-drill.sh` takes the update story out of isolation: an
ENROLLED, ONLINE endpoint under a live broker gets the full treatment. The
device view reports the announced old version; a signed, fetched,
hash-verified candidate swaps the running binary path in place with a prior-
version backup retained; after a process restart the SAME device id
re-registers announcing the new version; the pre-update job stays
`succeeded` with its spawn ledger at exactly one invocation (an update is
never a re-execution). It also drills the nasty middle case: a hash-CORRECT
but BROKEN candidate (runs, cannot report a version) is refused by the swap
probe BEFORE anything moves - live binary untouched, running endpoint never
stopped, still online. First run also surfaced (and this PR fixes) a
stuttering error string: "staged candidate candidate probe failed". Service
stop/start ordering, reconnection watching and Termux scheduling stay pilot-
host acts, printed in the script limits.

## Signed-release chain drill

Every gate is asserted exactly (N2): each rejection requires the specific
machine token (`UPDATE_UNTRUSTED`, `UPDATE_EXPIRED`, `UPDATE_DOWNGRADE`,
`UPDATE_CANDIDATE_MISMATCH`, `refusing to install`) **and** a non-zero
exit, and the good path's JSON payload fields are checked - print-only
rejection lines are gone. Negative controls confirm the assertions bite:
with the staged-bytes tamper removed, the drill fails on "the gate
accepted a broken artifact", and simulating a double invocation makes the
crash drill die with the duplicate-execution invariant.
`update-release-chain-drill.sh` rehearses the whole update contract on a dev
host against real built binaries: sign a manifest, serve the artifact over
local HTTP, then walk every gate — untrusted key, tampered manifest, expired
manifest, disallowed downgrade, tampered staged bytes — before finishing with
a clean fetch, `verify-binary`, and a guarded `update swap` (including an
`-expect-version` refusal that leaves the installed version alone). It runs
in a temp scratch, touches no service and no pilot state, and is safe to
re-run. Running it on the actual pilot hosts is what would tick UPDATE-01;
this drill shows the chain and every rejection behave as designed.
`update-release-chain-drill.ps1` is the portable PowerShell counterpart for
Windows hosts (and anywhere pwsh 5.1+/7+ exists): same gates, same shape, but
the artifact server is an in-script PowerShell `HttpListener` job — no Python
dependency on the pilot box. The integrated script completed against native Windows artifacts with
its server job cleaned up; see the integration review. A Windows non-admin
run may require the printed loopback URL reservation or elevation. Keep that
reservation limited to the disposable local drill endpoint.
Manifest JSON is hand-built because `ConvertTo-Json` array behaviour differs
between PowerShell 5.1 and 7+ — byte-identical input on both.

## Job history drill

`scripts/lab/jobs-history-drill.sh` rehearses the retained-job history page as an
operator sees it: a live endpoint runs five real jobs (succeeded, failed,
timed_out, cancelled and an offline-queued job past its TTL) and the CLI listing
is then checked against the broker's own counts. Recovery is rehearsed on the
same fixture: a job is resolved from the caller's own request id, without the
broker's job id.

- **The card and its list cannot disagree.** The `attention` page total must equal
  `counts.attention`, every row must be inside the aggregate, the succeeded job
  must never appear, and each of the four attention outcomes must be present.
  Deleting the broker's aggregate branch fails the run with
  `attention page total 0 but counts.attention 4`; making the CLI filter locally
  instead of passing the token fails with `attention page total 5 ...`.
- **The CLI is a transport, not a second filter.** The raw authenticated API is
  asked the same question and must answer with the same total, and a one-row
  `attention` page still reports the aggregate's own total - a client-side filter
  applied after paging cannot produce that pair.
- **A created-time window answers in seconds, inclusively.** A `since`/`until`
  window bracketing the run must return all five jobs with the global counts
  untouched, a far-past or far-future window must answer empty, a `+10:00` bound
  must give the same page as its UTC equivalent, and paging inside a window keeps
  the total. An inverted window and a non-RFC3339 bound must both refuse naming
  their reason; answering instead fails the run with
  `an inverted window was answered instead of refused`.

- **Recovery by request id.** `tendril jobs -request-id` must resolve exactly the
  record the submit returned, and `tendril job -request-id` must reach the same
  job; an unknown id refuses naming both explanations (never submitted, or swept)
  and prints nothing. Dropping the broker's request-id branch fails the run with
  `request-id lookup returned 5 rows for a request id the schema keeps unique`.

- **An unconfirmed cancellation is countable and selectable.** With the endpoint
  killed, queued work is cancelled so the aggregate states a fact about stored
  state rather than a race: the `cancelling` page must equal `counts.cancelling`,
  name the right job and still report it as `queued`. Reconnecting the endpoint
  must drain the aggregate and settle the job as `cancelled`. Removing the
  settled-state condition fails the run with
  `outstanding-cancellation page held 2 rows`, because the already-cancelled job
  from an earlier case also carries a recorded request.
- **Global counts are global.** Filtering and pagination never rewrite them.
- **Typos refuse.** `attantion` must come back as the broker's 400
  `unknown job state`, never as an empty page.

This is CLI/API rehearsal on synthetic lab hosts. It says nothing about the
dashboard's own shortcut wiring, which is verified separately, and it is not
installed-host acceptance.

## Retention sweep drill

`scripts/lab/retention-sweep-drill.sh` rehearses broker storage retention and, more
importantly, what a *device* does with a request whose broker record is gone. A
real job runs once with an observable side effect; two records are then aged
inside the drill's **own throwaway SQLite store** (there is no supported way to
backdate a job, and the sweep keys off the stored `Updated` value — never run this
against an installed broker's state directory) and the broker is restarted, which
triggers the startup sweep.

- **The sweep keeps what it must.** The aged terminal record is deleted and its id
  answers `job not found`; the aged **queued** record survives untouched, because
  non-terminal records are never swept however old they are; a fresh terminal
  record is untouched; the broker logs one sweep line, which the drill greps for
  rather than inferring.
- **Replay protection is not one store's job.** Resubmitting the swept request id
  is accepted by the broker again, but the endpoint's durable journal **replays**
  its stored record: the side-effect counter stays at one and the record returns
  to broker history under its original id. After a second sweep the drill deletes
  that lab endpoint's journal — deliberately, and only inside scratch space — and
  the same request id then **executes a second time**. Deleting a ledger on a live
  host is unsupported; the drill exists to show why that warning is load-bearing.
- **Counts survive the churn.** After two sweeps the history page total and the
  store-wide `counts.total` still agree, and neither swept record reappears.
- **The ordinary expiry path, not just destruction.** With
  `journal_retention_hours` set short, a fresh acknowledged journal record
  survives an endpoint restart (the setting alone prunes nothing) while an aged
  terminal one is pruned at startup; once the broker window has passed as well, the
  same request id executes a third time with no ledger destroyed anywhere. Journal
  records are named `sha256(job-id).json`, so the drill derives the name rather
  than guessing it, and it insists the journal holds exactly one record before
  pruning is asserted.
- **Ambiguous outcomes are never re-run.** A job killed mid-execution stays
  `outcome_unknown` across an endpoint restart, with an invocation counter that
  never exceeds one, and once its record has been resolved and acknowledged it
  ages out of the journal while the broker still carries the ambiguous outcome.
- **The 1,000-record cap and who it may evict (S8).** With the broker stopped the
  store is filled past the cap (`1011 records = 4 real + 1006 synthetic terminal + 1
  ancient queued`), then the restarted broker must trim to exactly 1,000 and report
  the deletions: `the sweep removed exactly 11 records to reach the cap - the 10
  oldest terminal ones went, the 10 newest stayed, and the store's oldest record
  overall (queued, 2020) is still readable at HTTP 200`. The point of the ancient
  **queued** record is that the cap is not allowed to evict unresolved work, so the
  single oldest record in the store is precisely the one that must survive; the API's
  own `total` is checked against the store so the operator's view cannot drift. Three
  compilable controls, each failing its own invariant: removing the trim entirely
  gives `the restarted broker never reported a retention sweep, so the cap was not
  applied at startup`; sorting newest-first gives `10 of the 10 oldest synthetic
  terminal records survived the trim`; and letting non-terminal records be trim
  candidates gives `the cap evicted an unresolved (queued) record - the bound is not
  allowed to cost the operator outstanding work`.
- **What the cap costs (S9a-S9d).** A store sitting at the cap refuses new work: a
  submission is answered `409 RESOURCE_LIMIT: broker retention full`, and the drill
  proves it was the **record count** that bound it (the store holds ~300 KB, nowhere
  near the 128 MiB logical budget) with the device verified online, so the refusal
  cannot be mistaken for a device problem. The exhaustion case is then constructed on
  purpose: 1,010 records of which only four are finished. The sweep removes those four
  and **stops there**, leaving the store deliberately above its nominal 1,000 bound
  rather than evicting outstanding work, and the history API reports the same 1,006.
  Two controls: skipping the trim when there are too few terminal records is caught
  *only* by this section (`the sweep deleted nothing in the exhaustion case, want all
  4 terminal records and not one more`), and lifting the admission bound makes the
  refusal disappear (`the submission was not refused with the store-full token`). What
  the drill records but does not resolve: the same `RESOURCE_LIMIT: broker retention
  full` token answers both the record-count bound and the 128 MiB budget, so an
  operator cannot tell from the message which one they hit.

**The 128 MiB budget, on its own (S10a-S10c).** The other term in the same admission
check is rehearsed separately: the store is filled with 66 finished records carrying a
2 MiB payload each - `66 records but 138434142 bytes` - so the record-count bound is
clear by a factor of fifteen and only the budget can refuse. It does. Then the
comparison that matters for operators: the count regime (S9a) and the budget regime
(S10b) answer with the **identical** token, asserted by extracting and comparing the
two machine strings rather than by reading the code. Two attribution controls show the
two sections pin different things rather than the same thing twice: raising the budget
to 1 TiB is caught **only** by S10 (`a submission into an over-budget store was not
refused`), and disabling the count bound leaves S10's refusal in place - checked on a
deliberately patched scratch copy, because the real drill exits at its first failure
and cannot otherwise show a later section passing.
 While a job is still
  outstanding, the broker re-delivers its record on reconnect, which re-stamps the
  journal file - so "the record was still there" cannot distinguish *kept* from
  *pruned and restored*. The drill detects that and prints which case it observed;
  the pruning condition itself is pinned by
  `TestJournalPruneKeepsUnackedRecentAndNonTerminal` in `internal/endpoint`, not
  by this drill. An earlier revision of the drill passed a mutant that prunes
  unresolved records, which is how that limit was found.

`retention_hours` (broker) and `journal_retention_hours` (endpoint) both default to
720 hours and are configured independently. Broker deduplication and endpoint replay
protect independently; re-execution requires neither to retain usable evidence.

## Native tray and Android notification
`tendril-tray` is the supported signed-in-user companion for Windows and Ubuntu
and the persistent notification companion for Android Termux. See
[Presence](../../docs/PRESENCE.md) for the protected local dashboard, status
snapshot, installation and observed lifecycle limits.

Use `install-tray.ps1` with the canonical GUI Windows build, `install-tray.sh`
for Ubuntu, or `scripts/android/install-presence.sh` inside Termux. Each uses
the same native companion and ownership-proved dashboard launch protocol.

The earlier `tray-windows.ps1`, `presence-ubuntu.py`, and `presence-termux.sh`
implementations are retired experiments. New installation through
`install-user-tray.ps1` and the Ubuntu legacy autostart installer is refused.
Legacy files remain for identifying and explicitly removing old startup
entries; they are not an alternative supported presence path. Inspect and
remove the matching old task/autostart/Boot entry before enabling native
startup. Do not run both companions or infer desktop acceptance from an
old fixture-only check.

## Interactive user tasks

Build background Windows executables with `scripts/build-windows.ps1`. The task
and tray installers reject console-subsystem binaries. Interactive ADB,
user-endpoint and dashboard tasks start GUI executables directly, avoiding a
PowerShell startup window; the service-account backup task runs in Session 0.
Native jobs and ADB helpers suppress console allocation and request hidden
startup. ConPTY keeps terminal output connected while requesting hidden startup.
The explicit Open dashboard action intentionally opens the browser.

`install-adb-task.ps1` registers `Tendril ADB Bridge` for the selected account's
interactive logon at limited privilege. It defaults to the current account and
`Tendril` beneath UserProfile. Override `-RuntimeRoot`, `-ConfigPath`, and
`-Account` explicitly when needed. Stage the existing paired-ADB endpoint and
config first with access restricted to that account, SYSTEM and Administrators.
Registration does not start the task. Verify any manual runner has stopped
before using `Start-ScheduledTask -TaskName 'Tendril ADB Bridge'`.

`install-user-endpoint.ps1` registers `Tendril User Endpoint`, the signed-in
session companion: an endpoint running inside the selected account's own
interactive session (identity = that account, never the service). Enroll it
first as a second route of the same logical device (`device_id` claim with
`route` set to `user`), staged under that account's runtime with access
restricted to it, SYSTEM and Administrators. Session selection is explicit —
account SID plus an at-logon trigger — and nothing is inferred from the
service identity or console state; while the user is logged out the route is
simply offline. `uninstall-user-endpoint.ps1` verifies the task's scope, account and
action before stopping it, waits for the owned endpoint to exit, then removes task and
wrapper only; enrollment, keys and state remain (revoke the route explicitly).

The dashboard has its own independent task, protected launcher key and browser
shortcut; see [Dashboard](../../docs/DASHBOARD.md). Its installer supports
`-RuntimeRoot`, `-ClientConfig`, `-Account`, and `-DesktopPath`; it remains bound
only to `127.0.0.1:9460`. Neither task grants a new Android pairing or silently
switches the selected execution identity.

See [Android provisioning](../android/README.md) for Termux installation and
[Operations](../../docs/OPERATIONS.md) for the broader lifecycle contract.
