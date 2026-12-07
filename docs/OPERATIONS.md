# Tendril operations

For the private trusted-branch Linux runner, see [Self-hosted CI](SELF_HOSTED_CI.md).
It is separate from endpoint installation and from PR/Windows hosted checks.

This guide describes the native Windows controller, Windows and Ubuntu endpoints, Android Termux endpoint, and separate paired ADB route. Use [MVP](MVP.md) for the implemented contract and [Verification](VERIFICATION.md) for observed behaviour and limitations.

Paths below are portable installation defaults or placeholders, not a deployment inventory. Select the intended host, execution account, private network and protected local directories before installation. Consult the operator's deployment-specific instructions; keep those instructions, hostnames and credential-provider details outside the repository.

## Component placement

For an enrolled Windows computer that needs management tools for a new harness,
use [Management bootstrap](MANAGEMENT_BOOTSTRAP.md) and the root [setup
instruction](../SETUP.md). The source implementation uses an explicitly granted
operator identity on the existing private transport; it does not copy the
controller credential or change the endpoint's execution identity.

### Journal pressure and silent streams

Full endpoint results remain capped at 1,000 records / 128 MiB. With a capable
broker, pressure atomically replaces resolved, fully acknowledged terminal output
with replay receipts (separate ceiling: 100,000 records / 32 MiB). Receipts retain
the complete original request on the endpoint so its digest can still be verified;
keep their directory private. The broker's receipt removes executable request
payloads. Normal retention remains 720 hours from the original terminal update;
compaction and duplicate delivery do not extend it. Active, unacknowledged and
unknown outcomes are not reclaimed; update acceptances are protected until expiry.

Upgrade the broker before receipt-capable endpoints. Once an endpoint holds a
receipt, older brokers are explicitly refused. Never delete journals or raise
limits as a substitute for reconciling exhausted protected history. Back up state
and inspect the exact retained request IDs; do not resubmit uncertain work.

Online now means ready with endpoint traffic within 90 seconds, not successful
execution of every capability. A silent connection expires on the next 10-second
stream tick; API admission observes the freshness limit immediately. `last_seen`
is the last observed inbound message, persisted periodically and on disconnect,
so an abrupt broker crash can leave a conservatively older timestamp. Verify an
authorized command and independent readback after any separately approved rollout.

| Component | Execution context | Default location or configuration |
| --- | --- | --- |
| Windows controller broker | `TendrilHost` Windows service; verified as LocalService | Common application data `Tendril\bin` and `Tendril\host` |
| Controller CLI and MCP | Authorized operator account | Operator-selected protected local directory; client config references CA and token files |
| Paired ADB adapter | Account owning the selected Android pairing | Separate endpoint config and protected state; optional `Tendril ADB Bridge` task |
| Ubuntu endpoint | `tendril-endpoint.service`; account/profile chosen explicitly | `/opt/tendril/tendril-endpoint` and `/var/lib/tendril` |
| Windows endpoint | `TendrilEndpoint` Windows service; profile chosen explicitly | Common application data `Tendril`; `endpoint.json` config |
| Android Termux | Termux application UID and foreground service | `$HOME/.local/bin/start-tendril`; `$HOME/.local/share/tendril/config.json` |

Common application data normally resolves to `C:\ProgramData`; obtain the actual path through the OS instead of assuming a particular user profile. Windows user-task helpers use a configurable runtime location beneath the current user profile by default. A service must not depend on another account's virtualized application-data alias or interactive mapped drive.

## Private network and state

The device listener uses an explicitly selected private interface and allowed subnet. The conventional port is **9443**; choose another unused port if needed. The authenticated client HTTPS API uses loopback on **9444**. Endpoint connections are outbound and add no inbound Tendril listener. MCP defaults to stdio; its optional authenticated HTTP transport is loopback-only.

Verify the effective listener, exact-program firewall scope and access from authorized endpoints. The client API must remain unavailable through the controller's LAN address. Check IPv6 separately if enabled. Do not create a public proxy, DNS route, tunnel, NAT rule or WAN listener as part of installation. Authentication alone does not make a service private.

The broker state contains its CA, server identity, operator credential, SQLite database and retained job payloads. Restrict it to the broker service identity and required local administrators. Restrict each endpoint's keys and journal to its execution account and authorized administrators. Use local disk, not a shared source checkout or network drive. A root-owned Unix state directory should be mode `0700`; Windows state requires appropriate explicit ACLs. Output and artifacts can be sensitive even when a command appears harmless.

## Transfer queue receipts

The disk-backed client transfer queue finishes its current receipt transaction
before releasing its dispatcher lock, including after caller cancellation.
Waiting for another local database writer has no separate receipt deadline.
Storage errors still fail visibly; interrupted work retains its original
request ID for recovery. SQLite full synchronous durability remains enabled.

## Build

Dependencies and checksums are pinned in `go.mod` and `go.sum`. Verified builds used Go 1.27.3. From the repository root on Windows:

```powershell
.\scripts\build-windows.ps1
```

The [canonical Windows builder](../scripts/build-windows.ps1) packages the host, endpoint, MCP adapter, dashboard and tray with the GUI subsystem so background startup does not allocate a console. The CLI and CSR utility remain console applications. The MCP adapter retains its stdin/stdout transport. Use `-GoExecutable <go.exe>` when Go is not on `PATH`, `-Command tendril-endpoint` to select a component, or `-OutputDirectory <directory>` for separate staging. Do not overwrite packaged background binaries with generic console-subsystem builds.

For a release build, pass `-Version <release-version>` to the helper. It stamps `protocol.BuildVersion` while preserving each executable's subsystem. The identifier must be one ASCII token of up to 128 characters, beginning with a letter or digit; letters, digits, dots, plus signs, underscores and hyphens are accepted. Without the option, the source version remains unchanged. Every endpoint announces its build version at connect, the broker records the
last value per device, and `tendril devices` plus the dashboard show it (an empty version means an
endpoint older than version reporting). `tendril version`, `tendril-host -version` and
`tendril-endpoint -version` report the same identity. This is observation only: the wire
compatibility gate is the protocol version, not the release version.

Windows CI uses the same builder and [packaging check](../scripts/test-windows-packaging.ps1). The check rejects console or truncated inputs for background installation and reads the stamped version from the GUI endpoint and console CLI through captured stdout. These checks do not replace observing the installed background processes and desktop behavior.

For Ubuntu, build `./cmd/tendril-endpoint` with `GOOS=linux`, `GOARCH=amd64`, and `CGO_ENABLED=0`. If temporarily setting these environment variables in a Windows shell, restore their previous values afterwards. Verify the resulting binary on the actual target and under its service identity.

Android requires a genuine Android PIE binary. The [Android helper](../scripts/android/build-android.ps1) accepts explicit Go/NDK paths and `arm64` or `amd64`, using NDK r30/API 24 with cgo for Android's native resolver:

```text
scripts/android/build-android.ps1 -GoExecutable <go-executable> -NdkRoot <NDK-directory> -Architecture arm64
```

A successful crossbuild alone does not establish ABI, DNS or device runtime behaviour.

## First installation and enrollment

The [deployment helpers](../scripts/lab/README.md) are scoped operator tools, not a general unattended installer. Review their parameters and the intended privilege/profile before use.

1. Choose protected local staging, runtime and client directories. Resolve physical paths before using another account or a Windows service. Do not stage enrollment secrets in the source checkout.
2. Initialize a **new** broker once. Replace every placeholder below with the intended private host/network and protected absolute paths. Do not initialize over an existing broker state directory or replace its CA as an update step.

   ```text
   tendril init -state <host-state-directory> -listen <private-host:9443> -server-name <private-TLS-hostname> -allow-cidr <authorized-private-CIDR> -out <client-config-file>
   ```

3. Protect the final broker directories before copying its binary and initialized state. Set `host.json` to the final state directory and private listener. Install the native service with [`install-controller-host.ps1`](../scripts/lab/install-controller-host.ps1), supplying the intended private bind address and allowed subnet. Verify the resulting service account, config, listener and firewall boundary.
4. Create an enrollment specification with the target's `name`, `route`, `profile` and `capabilities`. A new `termux` / `termux-app` enrollment without `device_id` may omit `capabilities` (or use `null`) to select the standard shell/files preset, including `transfer`; explicit lists remain authoritative. All other enrollments require an explicit nonempty capability list. An optional `device_id` attaches another explicitly verified route to an existing logical device. Write the ticket to a protected file:

   ```text
   tendril enroll -config <client-config-file> -file <enrollment-spec-JSON> -out <protected-ticket-JSON>
   ```

5. Transfer endpoint configuration, the pinned public CA and any required authorization through the operator's approved authenticated channel. Private endpoint keys are generated locally. Do not place tokens in command arguments, typed terminal input, issue comments or logs.
6. Use [`install-linux-endpoint.sh`](../scripts/lab/install-linux-endpoint.sh) on Ubuntu or [`install-windows-endpoint.ps1`](../scripts/lab/install-windows-endpoint.ps1) on Windows, with the intended install/state locations and service identity. Follow the [Android guide](../scripts/android/README.md) for Termux. These endpoint installations require no new inbound Tendril listener.
7. Confirm the expected device route, profile, actual account and capabilities through the broker. Verify private runtime files and perform a scoped command plus independent file readback through that exact route. Delete consumed or expired bootstrap authorizations when no longer required; preserve live identity and journal files.

Enrollment tickets expire after 15 minutes and bind to one CSR. Retrying the identical CSR can recover the same certificate. For installations where authorization should remain on the operator host, use the public-CSR flow:

```text
tendril-endpoint -config <endpoint-config> -prepare-enrollment
tendril-enroll-csr -broker <private-host:port> -server-name <TLS-name> -ca <public-CA-file> -csr <public-CSR> -ticket <protected-ticket-JSON> -out <public-reply-JSON>
tendril-endpoint -config <endpoint-config> -complete-enrollment <public-reply-JSON>
```

Only the public CSR and signed reply cross this bootstrap path. The endpoint verifies the reply against its locally generated key and pinned CA. Never serve private keys or enrollment bearer tokens through an unauthenticated file bridge.

## Android and ADB ownership

Termux shell/files run as the Termux application UID. ADB uses the selected account's existing paired Android connection and reports the Android shell identity. Keep the ADB server local to the controller. Verify the selected phone and bind the routes explicitly; permission denial never authorizes a silent fallback between them.

A physical phone can connect to the broker over its private LAN. An emulator may instead use the documented loopback TLS forwarding helper and explicit ADB reverse mapping. This is a distinct transport dependency, not proof of direct device DNS/network access. Remove temporary bootstrap listeners and their named mappings when finished; preserve only explicitly required runtime transport. Never enable legacy network ADB as a shortcut.

If using a logon task for the ADB adapter, register it under the account owning the pairing and configure a single instance. Before starting it, check for a manual endpoint using the same state. The endpoint's state lock prevents a second runner. Task registration and a running instance do not prove recovery after a real logon cycle.

Termux wake locks and foreground execution have battery costs and do not guarantee survival of Android/OEM termination. The verified phone installation blocked Termux:Boot through Play Protect; that decision was respected. The emulator accepted the add-on, but reboot recovery remains unverified. Where no working boot integration is installed, open Termux after restart or force-stop and run:

```sh
nohup "$HOME/.local/bin/start-tendril" >/dev/null 2>&1 < /dev/null &
```

The [Android guide](../scripts/android/README.md) records the tested foreground/background and viewer behaviours. Do not describe the phone as permanently available.

## Observe and recover jobs

For attaching Codex, OpenClaw or a custom harness, follow the root [agent integration handover](../handover.md). Its `scripts/check-integration.py` helper checks the actual stdio adapter and broker discovery without dispatching an endpoint job. An agent running elsewhere needs an authorized controller-side executor; the client API remains loopback-only.

Use the protected client config selected during installation. Commands below run from a source checkout with built binaries; installed copies accept the same arguments.

```powershell
$clientConfig = Join-Path $env:USERPROFILE 'Tendril\client\client.json'
& '.\bin\tendril.exe' devices -config $clientConfig
& '.\bin\tendril.exe' job -config $clientConfig -id $JobID -wait 10s
```

Replace that default client-config path if the installation uses another location. The stdio command is `tendril-mcp -config <client-config-file>`. Closing an MCP process does not cancel admitted work.

Use `tendril-mcp -config <existing-client-config> -export-integration <new-directory>`
to generate a private receiving-agent bundle without modifying any harness.
For opt-in authenticated loopback HTTP, token provisioning, process ownership and
the independent SDK drill, follow [MCP integration](MCP_INTEGRATION.md).

Preserve the exact request and its `request_id` after a lost submission reply. Retrying the identical request recovers its original job; changing payload under the same ID conflicts. Generating a new ID can execute another operation. A broker restart during an observed Ubuntu job recovered the original result after the client reopened, with one invocation in the target ledger.

Treat `outcome_unknown` as unresolved side effects. Inspect the target rather than automatically resubmitting. Cancellation is a request until the final result and native process state establish its effect. ADB client termination cannot prove remote Android process termination.

Broker storage retains the original 1,000 full-record / 128 MiB normal-pool bounds, including 2 MiB reserved for each pending/new result. Eligible completed results are compacted in the same transaction as admission, so a full completed history does not block commands. Receipts retain original job/request IDs, payload and record digests, outcome and identity, within a separate 100,000-record / 32 MiB metadata bound. `history_pruned`, `truncated` and `RESULT_PRUNED` explicitly mark full request/output bytes unavailable. The CLI refuses `-result-dir` export from a receipt; updated MCP marks it as an error. Same-request retries return the original ID, changed payloads conflict, and endpoint replay does not rehydrate pruned output. History and request-ID lookups include receipts.

`tendril jobs -capacity` (`GET /v1/jobs/capacity`) reports normal full records/bytes, pending reservations and receipt storage; this is logical accounting, not SQLite/WAL disk size. Recovered history retains its separate allowance. Capacity errors distinguish protected job count, protected bytes/reservations and request receipt exhaustion. Failed admission dispatches nothing and commits no partial reclamation. Inspect unresolved work or export/reconcile history; do not raise limits or delete journals as a routine remedy.

Sweeps run at startup and every six hours. Eligible settled records and receipts expire after `retention_hours` (default 720), measured from the original observation; retries and compaction do not extend it. Sweeps also compact eligible full results above their bounds. Unknown outcomes, pending recovery and update acceptances before their deadline remain protected. `retention_sweep_seconds` defaults to 21600; nondefault bounds are logged at startup, and changes require a broker service restart. The full-result count can remain over its bound if outstanding work alone exceeds it: it is never erased to force the count down. Pressure compaction, single-execution retries across restart, and separate count/byte refusal are rehearsed by [`retention-sweep-drill.sh`](../scripts/lab/retention-sweep-drill.sh).

The receipt schema is additive and included in normal backups. Before upgrading, take a protected consistent store/binary backup and check for active commands, transfers and terminal sessions. Keep service identity, certificates, broker ID and private listeners unchanged. Rollback must account for the matching store: an older binary cannot interpret receipts (a database guard prevents accidentally inserting their requests again). Do not restore a pre-upgrade database after new work has been admitted without reconciling those outcomes. Prefer a forward correction that retains receipts. No host reboot is required.

What then happens **on the device** is a separate question, and it was measured rather than assumed (`scripts/lab/retention-sweep-drill.sh`). With the endpoint's replay journal still holding the record, a resubmitted old request id is accepted by the broker, and the endpoint **replays** its stored record instead of running the operation again; the record reappears in broker history under its original job id. After the broker record is swept again and the endpoint journal is also absent, the same request can execute a second time. Broker deduplication and endpoint journal replay protect independently; re-execution requires neither store to retain usable matching evidence. The windows are configured independently: `retention_hours` in `host.json` for the broker, `journal_retention_hours` in the endpoint configuration for the journal, each defaulting to 720 hours. Re-execution requires both stores to lack usable matching evidence. The aged-out path was rehearsed as well, not just destruction: with `journal_retention_hours` set short, a fresh acknowledged record survives the restart while an aged terminal one is pruned at endpoint startup, and once the broker window has passed too, the same request id executes again without any ledger being destroyed anywhere. Only the journal's pruning condition matters, so a record that is non-terminal or not yet acknowledged to the broker is never dropped (`TestJournalPruneKeepsUnackedRecentAndNonTerminal` pins it: fresh, unacknowledged and partially-acknowledged records all survive; only a terminal, fully-acknowledged, aged one goes). A job whose device died mid-execution stays `outcome_unknown` and is **never** re-invoked when the endpoint comes back - the drill counts invocations, not just states. Once that ambiguity has been resolved and acknowledged, the endpoint's own record ages out like any terminal one, and from then on it is the broker's window that still carries the ambiguous outcome. Deleting an endpoint journal to free space destroys the only remaining evidence and is unsupported; uninstall helpers keep journals by default for this reason.

Resumable transfers need the `transfer` capability on the target route.

New standard Termux enrollments include it by default when capabilities are
omitted. Existing device grants are unchanged by a broker or endpoint upgrade;
adding it requires deliberate re-enrollment with the existing device ID and
the intended full capability list on both sides. Discover the actual granted
capabilities before transferring. Android files remain subject to the Termux
UID and storage permissions, even with the transfer grant.

```powershell
& '.\bin\tendril.exe' upload -config $clientConfig -local .\report.zip -remote C:\Tendril\uploads\report.zip -device $DeviceID -route native -mode create
& '.\bin\tendril.exe' download -config $clientConfig -local .\collected.zip -remote C:\Tendril\out\collected.zip -device $DeviceID -route native
```

Files stream in 64 KiB chunks; the endpoint stages uploads inside its own state directory, so watch that disk while large uploads are active. The source no longer applies a 4 GiB ceiling, but older components do and an actual larger transfer has not been qualified. If a transfer, endpoint or connection dies mid-flight, re-run the same command with the `-request-id <id>` shown in the interruption message; uploads resume from the recorded offset and downloads continue from their local `.tendril-part` file instead of starting over. A download pins the source's size and hash at open: if the endpoint file changes during the transfer the finalization fails with `TRANSFER_CHANGED` and the partial bytes are kept for a fresh transfer. A finalization that fails size or hash verification keeps upload staging retryable; staged bytes are released automatically at the 24-hour transfer expiry, or explicitly with `POST /v1/transfers/<id>/abort` on the client API. After a broker restart an upload's recorded offset can lag by up to 4 MiB and the resume replays that window.

For a large backlog, put a JSON object on each line of a private local manifest,
with `direction`, `device_id`, `route`, `profile`, `local_path` and
`remote_path`; uploads may specify `mode` and `expected_sha256`. Use an absolute
local path. A queued replacement requires the expected target SHA-256; this
precondition limits accidental repeated mutation if a broker receipt expires.

```
tendril queue-import -queue-db /private/queue.db -batch stable-batch-id -file /private/files.jsonl
tendril queue-run -queue-db /private/queue.db -config /private/client.json -workers 4 -watch
tendril queue-status -queue-db /private/queue.db
tendril queue-list -queue-db /private/queue.db -queue-state attention -limit 50
tendril queue-retry -queue-db /private/queue.db -id 123
```

Use platform-appropriate absolute paths on Windows. A completed batch ID binds
to the exact manifest; repeat it unchanged to verify the same import. An
interrupted import remains inactive and can be resumed with the same manifest.
The queue retains paths, request IDs and outcomes in a private SQLite database;
it never stores the client token. A single dispatcher lock prevents concurrent
recovery, and interrupted transfers retry with the same request ID. A watched
dispatcher runs only while its process is alive; this source change does not
install an automatic background service. Individual files, target permissions,
disk space and the existing 24-hour transfer-receipt lifetime still matter.

Placement across volumes: when an upload target is on a different volume than the endpoint's state directory (a secondary drive, Android shared storage), finalization streams the staged file beside the target and moves it into place; that placement is not atomic, can leave a `.tendril-copy-*` temporary after a crash, and doubles peak disk use for the file. Read-only or unwritable target volumes fail explicitly with the staged bytes kept. Prefer targets on the endpoint's own volume when atomic create/replace placement matters.

**Asking "what happened in that window".** `tendril jobs -since <RFC3339> -until <RFC3339>` bounds history by a record's created time. Bounds are **inclusive at whole seconds** — the same normalization the history order uses, because RFC3339Nano text sorts a trailing `Z` above a decimal point, and a bound that disagreed with the ordering would let a record sit on both sides of a window. An offset is accepted (`-since 2026-10-31T21:00:00+10:00`) and converted, so the operator may write their own local time; the broker compares instants, not clock spellings. An inverted window is refused (`until is before since`) rather than answered with an empty page that would read as "nothing happened then", and a malformed bound is refused with the expected form. `counts` remain global under a window, so a swept or absent record can be checked by comparing the window's total against the store-wide count.

**Recovering without the broker's job id.** You chose the request id, so it is the key you still hold after an interruption: `tendril jobs -request-id <id>` returns that one record (plus the unchanged global counts), and `tendril job -request-id <id>` waits on and prints it directly — `-result-dir` composes with either once the job settles. `request_id` is UNIQUE in the broker's store, so a lookup resolves to one record or none; a miss refuses with both possible reasons — never submitted to this broker, or swept by the retention window — and prints no record. On Windows the owner-only mode is **not** enforced by the CLI: `os.MkdirAll` and `os.WriteFile` ignore their mode argument there, so the result directory and its files inherit the parent ACL and the operator must place `-result-dir` somewhere already private (a per-user profile path). Use `-request-id` on the original submit for the same reason: re-running it with the same id resumes or deduplicates instead of starting a second mutation.

**Outstanding cancellations.** `tendril jobs -job-state cancelling` lists the jobs where a cancellation is on record and no endpoint has confirmed it yet — a queued job for an offline device sits here, because the request cannot be observed until that device returns. `counts.cancelling` in the same envelope gives the number across all retained jobs, and the page and the number resolve from one definition, so a filtered page can be checked against the count. A settled job leaves this set whatever its outcome: `cancelled` means the endpoint reported the end, while `outcome_unknown` means the endpoint went away mid-work and belongs to `attention` instead. History rows now carry the endpoint's own `termination` statement (bounded like the other display text), so a list distinguishes a process whose stop was observed from a settled job with no such statement, without fetching each record.

To read a settled job's captured bytes as **files** rather than base64 inside a JSON blob, add `-result-dir <dir>`: the CLI writes `<job-id>.stdout`, `<job-id>.stderr` (and `<job-id>.content` for file-read operations) as owner-only files under a `0700` directory, then prints a summary — state, exit code, the declared `encoding`, `truncated`, `termination`, `sha256`, and exactly which streams were captured. Bytes land as the endpoint reported them: no re-encoding, no added newline, no UTF-8 coercion, because a program that emitted binary or a Windows code page must not be silently rewritten. A stream the endpoint never captured gets no file; a stream captured as zero bytes gets an empty one — those are different facts. A job that has not settled is refused with its reason and writes nothing, because an empty file from a running job would read like a clean empty result. `scripts/lab/execution-semantics-drill.sh` rehearses the byte-exact hash comparison, the refusal, and the owner-only mode against a live endpoint.
## Service controls and updates

The Windows controller reports Running only after both configured listeners bind.
Only address-not-available is retried, on the same private address for up to 20
seconds. Startup/serve failures retain their actual error next to `host.json` in
`tendril-host-startup-failure.log` (64 KiB plus one backup, 4 KiB per entry).
The service reports startup checkpoints and treats operator Stop as success.
Install/update helpers enable and verify `FailureActionsOnNonCrashFailures` so
reported nonzero exits use the existing SCM recovery actions. Microsoft documents
that changing this flag can require the next system startup; a readback alone is
not proof that recovery occurred. See `scripts/lab/broker-startup-drill.ps1` for
an isolated native-service check without rebooting or touching installed services.


If the controller broker stops, `tendril-host` leaves `tendril-host-startup-failure.log` next to the
operator config it was started with: one bounded line with a UTC timestamp and the actual error.
Read that file before restarting - a Windows service exit code alone records only "Incorrect
function" and discards the bind, file, database or configuration reason. The file is not written on an
ordinary stop, and it now also records a failure to reach the service control manager at all - a
 host that never started the broker used to leave no trace beyond the exit code. Restart-on-failure still requires the service failure actions to be configured for
non-crash failures; that policy is set by the install/update helpers, not by this binary.

Inspect active jobs before stopping a service. An endpoint restart can interrupt work; broker and endpoint restarts have different effects. Run each command on its intended host with the required authority:

```powershell
# Windows controller
Get-Service TendrilHost
Stop-Service TendrilHost
Start-Service TendrilHost

# Windows endpoint
Get-Service TendrilEndpoint
Stop-Service TendrilEndpoint
Start-Service TendrilEndpoint

# Controller account owning the paired ADB task
Get-ScheduledTask -TaskName 'Tendril ADB Bridge'
Stop-ScheduledTask -TaskName 'Tendril ADB Bridge'
Start-ScheduledTask -TaskName 'Tendril ADB Bridge'
```

On the Ubuntu endpoint:

```bash
sudo systemctl status tendril-endpoint.service --no-pager
sudo systemctl stop tendril-endpoint.service
sudo systemctl start tendril-endpoint.service
```

For a bridge binary update, verify that the process using the exact ADB configuration has exited before replacing it. A task-stop return alone is insufficient. If a child remains, stop only the verified matching process; avoid terminating unrelated endpoints by executable name.

Signed release manifests give the update helpers a verification gate: `tendril update sign` on the build host (Ed25519 key kept off the fleet) and `tendril update verify` plus `tendril update fetch` on the target stage only an artifact whose signature, expiry, version and hash all check out. The scoped update helpers accept the gate directly (`-Envelope`/`-PubKey` on Windows with the tendril CLI staged beside the candidate; `--envelope`/`--pubkey` on Linux) and refuse to stop the service when the signed manifest does not admit the staged binary. Automatic application scheduling and independent recovery when a candidate never reconnects are not yet implemented; recovery today is the helper restoring its own previous binary.

Use [`update-controller-host.ps1`](../scripts/lab/update-controller-host.ps1), [`update-linux-endpoint.sh`](../scripts/lab/update-linux-endpoint.sh) or [`update-windows-endpoint.ps1`](../scripts/lab/update-windows-endpoint.ps1) for scoped updates after jobs are settled. Review the selected runtime paths first. Preserve configuration, keys and journals, retain the prior binary for recovery, and verify hashes, actual account and online state after replacement. These manual helpers are not a signed automatic update system.

## Uninstall and data choices

Uninstall helpers remove only owned components — the service, firewall rule, scheduled task, unit and binaries — and never touch other services. The handling of user data and keys is an explicit choice on every platform: state, keys and journals are **retained by default**, keeping the enrolled identity so a later re-install only needs a staged binary and config; the explicit removal flag deletes them and ends that installation's enrollment (the device must enroll again).

```powershell
# Windows controller (elevated): removes TendrilHost and its firewall rule
.\scripts\lab\uninstall-controller-host.ps1            # keeps state under the runtime root
.\scripts\lab\uninstall-controller-host.ps1 -RemoveState
.\scripts\lab\uninstall-windows-endpoint.ps1           # keeps config, keys and replay journal
.\scripts\lab\uninstall-adb-task.ps1                   # keeps bridge config holding the API token
```

```bash
# Ubuntu endpoint (root)
sudo bash scripts/lab/uninstall-linux-endpoint.sh              # unit and binary removed; state kept
sudo bash scripts/lab/uninstall-linux-endpoint.sh --remove-state
```

Inside Termux: `bash uninstall-termux.sh` removes the endpoint, launcher and boot entry, keeping the runtime directory; add `--remove-state` to end the phone's enrollment. Service deletion on Windows is asynchronous: if a helper reports a pending deletion, let it complete and re-run with the removal flag. Uninstall helpers do not revoke the broker-side device record; after removing a state directory, review and revoke stale devices on the controller.

## Connection liveness

Idle device streams are not silent: each endpoint sends a heartbeat frame every 30 seconds. This keeps private-network address translations warm (NAT paths drop silent flows) and exercises the broker's per-frame stream checks — version, epoch, revocation — on connections that carry no work. When a stream dies, the broker stamps the actual disconnect time on the device record, so "last seen" in `tendril devices` and the dashboard is the moment of departure, not the moment of connect.

## Closing another client's terminal session from the dashboard

The dashboard's session panel lists live terminal sessions with a **Close** button. It is proxied exactly like job cancellation: browser session cookie plus the CSRF header, forwarded to the broker's session-close API; a request without the CSRF header is refused before anything reaches the broker, a wrong token under a valid cookie is refused, and a close for an already-closed session surfaces the broker's own 404. Closing is a request: the attached client learns of closure on its next poll of the closed session, and the endpoint tears the session down per its normal guarantees.

## Re-enrolling a revoked endpoint (explicit re-admission)

Revocation is immediate for a connected endpoint: the broker closes its live stream and refuses the revoked certificate on reconnect even though the certificate itself is still inside its validity window. Re-admission is deliberate: request a new enrollment ticket that names the existing `device_id` (durable job history keyed by request id is untouched, and the fresh spec replaces capabilities/expiry while clearing revocation), then on the endpoint re-stage the enrollment token **and re-attach the `token_file` reference in its config** — enrollment consumes the token file and drops the reference — and clear the old `cert.pem`/`key.pem` together with any leftover `enrollment.csr`, then restart the endpoint. The same logical device id comes back online; work can be submitted against it again. `scripts/lab/identity-lifecycle-drill.sh` rehearses this whole sequence, plus backup/restore, on a dev host.

## Guarded binary replacement with independent recovery (`tendril update swap`)

After a staged artifact has been fetched and *verified* (`tendril update verify-binary`), replace the endpoint binary with `tendril update swap -binary <absolute current> -staged <absolute candidate> [-expect-version V]`:

1. the candidate must first **execute and report its version** (optionally matching `-expect-version`) — a broken or wrong candidate is refused before anything moves;
2. the current binary is renamed aside to `<name>.tendril-backup` (on Windows stop the service first: a running image cannot be replaced), then the staged file takes its place;
3. the **replaced path** is probed again; if it fails or misreports, the swap restores the backup itself and re-probes the restored binary to prove the recovery worked — recovery never depends on the candidate process surviving.

The tool prints `{applied_version, backup_path, rolled_back, prior_version}`; a rollback exits non-zero. Keep the backup until the service has restarted and reconnected with the new binary. This is the guarded *replacement* primitive of the update story: the scoped helpers (`scripts/lab/update-windows-endpoint.ps1`, `scripts/lab/update-linux-endpoint.sh`) additionally orchestrate service stop/start and watch for the **broker re-registration** before declaring success or rolling back again — that reconnect watch is the part scripts add above this primitive, and `update swap` is the shared core to reuse on platforms without a scoped helper (Termux endpoints today). Automatic application scheduling remains planned work under #13.

## Endpoint local health (presence surface)

Every endpoint can serve a **loopback-only** local health page for presence surfaces (tray menus, persistent notifications): start it with `tendril-endpoint -config <cfg> -health 127.0.0.1:9446`. `GET /health` answers JSON (device ID, name, route, profile, broker target, `connected`, `last_registered`, open terminal sessions, version, start time); `GET /` is a plain-text page a human can read. The bind is validated — a non-loopback address is refused at startup — and nothing served touches keys, tokens or operator credentials: the endpoint reports only its own agent state, exactly what presence on a device may show. A tray or notification loop should read this endpoint, never the broker API, on machines that hold no operator config. (Android: the same surface backs the Termux notification; see the lab scripts for Termux supervision.)

## Launch-proof openers

Openers (CLI `dashboard-launch`, tray) now run the nonce/HMAC **launch-proof** before ever sending the launcher key: the listener on the port must HMAC a fresh nonce with the key. A foreign process bound to the port cannot harvest the bearer credential — it fails the proof and the opener refuses to send anything. Servers predating the proof route answer 404 and openers fall back to the direct exchange, so mixed old/new installs keep working. After #70 merges, drill both directions: new opener against the old dashboard (fallback) and against the new one (proof succeeds, ticket redeems once); the pair was already cross-drilled on the dev host (new CLI minting a working ticket from a proof-capable dashboard).

## Verifying the dashboard boundary without a browser

The dashboard's access model can be re-checked with `curl` alone, no browser needed (the browser drill still owns rendering, but the boundary is scriptable): anonymous API calls answer `401`; a foreign `Host:` answers `403`; `POST /api/launch` requires the launcher key from the dashboard state directory and rejects *any* request carrying `Origin`/`Sec-Fetch-Site` (a web page can never mint a launch ticket); the one-time connect code from `/api/launch` is exchanged at `POST /api/session` for an HttpOnly SameSite=Strict cookie plus a CSRF token; state-changing calls without `X-Tendril-CSRF` answer `403`, with it `202`; a foreign `Origin` on GETs answers `403`. Note the job payload contract: submissions must carry `version` and `timeout_ms` (the web app fills these automatically; hand-rolled clients must not omit them).

## Windows signed-in-session companion

One logical Windows device can carry a second route, `user`, whose execution identity is the **selected signed-in account** rather than the service. The companion is an ordinary endpoint process enrolled under the same `device_id` with `route: "user"`, installed as a per-account at-logon scheduled task (`install-user-endpoint.ps1` / `uninstall-user-endpoint.ps1` in the lab scripts): the task principal is the account SID, the runtime is that account's own protected directory, and ACL checks refuse unexpected grants. Session binding is explicit — account plus logon trigger — so nothing about the desktop or console state is inferred from the service. While the user is signed out the route reports offline and commands to it fail as device-unavailable; identity never silently falls back to the service route. Removing the task leaves enrollment, keys and state in place; retiring the identity is an explicit revoke. Both per-user task uninstallers refuse a task outside the exact generated contract: expected name/root folder, selected SID, interactive limited principal, and matching direct GUI executable/config/working directory or the precise supported legacy wrapper. They use escaped exact WQL selectors and confirm the owned processes stopped before unregistering. `scripts/lab/task-ownership-test.ps1` checks contract variants; `task-ownership-drill.ps1` completed real disposable Task Scheduler stop/unregister while preserving a same-binary foreign-config task. The installed Windows logon/reboot drill (WIN-01) remains an owner acceptance step. See the [integration review](INTEGRATION_REVIEW_2026-10-29.md) for source and evidence scope.

## Device certificate renewal

Device certificates are issued for 90 days at enrollment. While connected, an endpoint checks its own certificate every six hours and requests renewal over its **own authenticated mTLS stream** once fewer than 30 days remain. The broker reissues against the verified peer identity — same device ID, route and public key, never frame-claimed — re-checks the live store (a revoked device cannot renew), and records the new expiry on the device record (visible in `tendril devices` as `cert_not_after`). The endpoint writes the new chain atomically and refuses it if the identity changed or it pairs with no key; the renewed chain takes effect on the next dial, never mid-connection.

An **already-expired** certificate cannot self-renew: the stream it would renew over no longer authenticates. Expired identities re-enroll with a fresh enrollment token (same procedure as first enrollment); the private key and journal survive on the endpoint.

Re-enrollment of a known **logical device** is explicit and history-preserving: create the enrollment ticket with the device's `device_id` in the spec, then on the endpoint remove the certificate file, re-arm `token_file` in its configuration (the endpoint deliberately clears it after each enrollment), and restart. The endpoint keeps its `enrollment.csr` beside the config and refuses a token whose recorded CSR does not match the local key — a safe retry binding. Re-enrolling with the **same private key** needs nothing removed beyond the certificate; adopting a **new key** means removing the key file and `enrollment.csr` together. The broker replaces the device record (fresh capabilities and expiry, revocation cleared) while durable job history keyed by request ID is untouched. A revoked device refuses new submissions (`PERMISSION_DENIED`) until re-enrolled; a bare ticket does not re-admit — only a completed enrollment does. Exercise the full ladder — expiry, renewal failure, active revocation, explicit re-enrollment — as part of the restore/identity drill.

## Interactive terminal sessions

`tendril terminal -device <id> -route <route> -profile <profile>` opens a
capability-gated PTY/ConPTY session. Ctrl-] requests closure. Terminals are not
journaled: reconnect never replays their input or resumes an old session.
`tendril sessions` lists live and closing sessions; `session-close -id <id>`
requests closure from another operator client. The response carries
`closing: true`, not a claim that the remote process has already stopped.

A closing session rejects new input and remains visible until endpoint cleanup
is observed. A busy outbound queue retains and retries the close request on the
periodic sweep. Ordinary open/input backpressure still returns `429
RESOURCE_LIMIT: device stream busy`; a refused open consumes no slot. The sweep
runs every second and requests closure after `session_idle_seconds` without a
poll (default 1,800). No new session needs to be opened to trigger cleanup.

The endpoint waits for shell exit and releases the terminal resources before its
final observation. Linux cleanup reaches foreground and background job-control
groups sharing the PTY's OS session; Windows uses a Job Object. Deliberately
creating a new Unix session or launching an external service is outside this
containment. Use durable jobs for work intended to survive a terminal detach.

`GET /v1/sessions/capacity` / `tendril sessions -capacity` report the 64-slot
ceiling, held slots, closed entries awaiting drain and available capacity. Pending
termination still holds a slot. Completion retains earlier queued output and
its final status separately; a 128-frame poll batch cannot erase trailing bytes
or the final reason. Output shed before admission to the queue is counted.
A client releases the slot by draining completion; an abandoned completed entry
expires after another configured idle interval measured from completion.

A lost device stream ends the session with `SESSION_LOST: device stream ended`;
idle cleanup reports `SESSION_IDLE_TIMEOUT`. Late pollers can read that reason
during the drain-retention interval. The CLI prints the reason on stderr while
keeping captured stdout bytes separate. Once drained or expired, the session ID
returns `404 SESSION_CLOSED`. These transient observations are not durable audit
records and do not prove termination on an unreachable device.

## Watching transfers in flight

`GET /v1/transfers` (or `tendril transfers`) lists transfer records newest-first with the live byte offset merged over the last persisted one; `tendril transfers` output feeds scripts and the dashboard shows staged transfers in its Transfers panel. Offsets advance across reconnects, so a stalled or resumable upload is visible without attaching to the original client process. The MCP adapter exposes the same view through `transfer_status` (whole list, or one record by `transfer_id`).
The same list answers "what stopped?" as well as "what is running?". `tendril transfers` accepts `-device`, `-route`, `-direction upload|download`, `-transfer-state`, `-limit` and `-offset`; `-transfer-state` takes an exact state or the `active` and `attention` aggregates, matching the job-history vocabulary. Every response carries `counts` over **all** retained transfers, independent of the filters, so a filtered page can always be checked against the unfiltered totals. A staged record whose 24-hour expiry has passed reads as `expired` and lands in `attention` rather than `active` — it is refused with `TRANSFER_EXPIRED` on the next chunk or final, so counting it as in-flight work would be wrong. Two honest gaps in that vocabulary: aborting a transfer **deletes** its record, so an aborted transfer never appears in the list, and nothing in the current code writes a stored `failed` state — a finalization that fails leaves the record `staged` until it expires. `attention` is therefore non-zero only through the expiry reading today.

## Revocation and identity lifecycle

`POST /v1/revoke` (or `tendril revoke -file`) stops a device identity: its live stream ends within the request, reconnects are refused, new submissions are refused, and its non-terminal jobs are reconciled — only jobs with durable evidence that they were never issued become `cancelled`; potentially dispatched work and legacy records without dispatch evidence become `outcome_unknown`. Treat `outcome_unknown` as attention work: the process may still have been running on the device when you revoked, and its real result never reached the broker. Re-enrollment is explicit and replaces the active credential generation for the selected device route; enrollment CSRs live beside the endpoint configuration file, so give each endpoint installation its own config directory. Endpoint certificates are issued for three months and expiry is enforced at each mTLS handshake — an expired endpoint cannot reconnect. Active credentials renew inside their final 30 days. An expired credential requires explicit re-enrollment. Before upgrading an older broker database, perform the operator-selected public-certificate migration in [Hardening](HARDENING.md); unbound legacy identities fail closed.

`GET /v1/jobs?state=attention` and `tendril jobs -job-state attention` select
failed, cancelled, timed-out, expired and unknown outcomes. Device/route and
paging filters compose with this view; global counts remain unfiltered.

Each successful broker (re)connection logs `registered with broker: device=... route=... epoch=...` in the endpoint log. That line is the reconnect signal update rehearsals and routine checks watch for: a service that starts but never emits it cannot reach the broker, and the update helpers use it to decide whether to keep a candidate or restore the previous binary.

## Broker backup and restore

```powershell
& '.in	endril-host.exe' -config $hostConfig backup -out $snapshot   # while the service runs
& '.in	endril-host.exe' restore -in $snapshot -state $freshDirectory
```

`backup` captures the durable store online (SQLite `VACUUM INTO`, consistent while the broker runs in WAL mode) plus the CA, server certificate, keys, operator credential and host configuration into one 0600 snapshot file. `restore` refuses to write into a directory that already has content. Restore preserves the CA but assigns a fresh broker installation ID and rewrites the absolute state path. Stop the old broker and deliberately switch selected endpoints to the restored authority; durable job records survive — resubmitting an old request ID to a restored broker replays the stored result instead of executing again. The lock is per state directory: a second broker started against the same directory exits immediately ("another Tendril broker owns ..."), which stops accidental double-running of the live or restored copy on that host. Cross-host duplicates are fenced on the endpoint side: each broker carries a persistent `broker_id` (announced at every handshake) and each endpoint remembers the identity it last served. If the same CA suddenly answers with a different `broker_id` — a second process running a restored copy while the old one is still authoritative — the endpoint refuses it ("BROKER_IDENTITY_MISMATCH", naming both identities) and stays offline rather than being silently re-pointed. After you have verified which broker is authoritative, set `"allow_broker_change": true` in the endpoint configuration to accept the new identity; this is the deliberate switch, not an automatic failover. Turn the override off again after the verified change. Scheduled snapshots are installed, not improvised: `install-host-backup-task.ps1` (Windows, daily task under SYSTEM at a chosen time) or `install-host-backup-timer.sh` (systemd timer, daily with jitter and catch-up) run the snapshot with retention — newest N survive, older ones in the snapshot namespace are removed — and their uninstall helpers remove the timer while retaining snapshot files as operator data. Off-box copies remain ordinary file copies; keep snapshots as protected as the state directory itself. Certificate renewal and helper-driven rollback are implemented; broader unattended update scheduling remains unimplemented. Do not delete deduplication journals merely to recover capacity — endpoints now prune their own replay journals safely: terminal records the broker has provably acknowledged are removed once older than the retention window (`journal_retention_hours` in the endpoint configuration, default 720). Unacknowledged, non-terminal and unknown-outcome records always persist, so a journal never drops an outcome the broker has not received. On a full journal the endpoint prunes aged eligible records and, with negotiated broker support, compacts recent acknowledged output into bounded receipts before refusing new work.

## Localhost dashboard

The dashboard is tracked in issue #18 and documented separately in [Dashboard](DASHBOARD.md). Its browser-session, launcher, access-boundary and real-workflow acceptance checks must be recorded independently of the established CLI/MCP evidence. No WAN dashboard deployment is authorized or implied by this guide.
