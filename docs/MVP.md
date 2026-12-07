# Tendril v0.1 implemented contract

Updated 30 October 2026. This document describes the working MVP and integrated source contract. Where the earlier architecture, protocol, platform and roadmap documents describe broader planned behaviour, this document defines what the current implementation actually supplies. The build identifies itself as `0.1.0-dev`; this is a private lab implementation, not a production-readiness claim. See the [integration review](INTEGRATION_REVIEW_2026-10-29.md) for the distinction between current source checks and installed pilot acceptance.

The existing agent on the controller reasons and calls tools. Tendril provides a native Windows broker, Windows/Ubuntu/Android endpoints, a local CLI and an MCP adapter (stdio by default, opt-in authenticated loopback Streamable HTTP). It introduces no additional LLM, planner or unattended reasoning service. The [MCP integration contract](MCP_INTEGRATION.md) defines generated handovers, harness settings, error recovery and current acceptance boundaries.

**Discover installed capabilities before acting.** At the 28 October 2026 integration check, the registered MCP adapter still exposed the original eight tools: `devices`, `exec`, `files_read`, `files_write`, `files_stat`, `files_list`, `job` and `cancel`. Current source defines twelve tools, including the transfer and session-status tools below; source availability does not establish that an installed adapter or broker supports them. Inspect the adapter's actual `tools/list` schemas, use `devices` to check the selected route's profile and granted capabilities, and confirm that the installed broker supports the required API. All three checks matter: an advertised tool alone does not grant a device capability or upgrade an older broker. Do not silently substitute another route or a shell operation when a capability is unavailable.

## Components and trust

Source addition (#204): an explicitly authorized operator computer can run its
own CLI, console and MCP using a separate native management identity over the
existing private listener. This does not expose the loopback HTTP API or turn
an endpoint enrollment into operator authority. The older loopback-only client
description below applies to releases through v0.1.13; see
[Management bootstrap](MANAGEMENT_BOOTSTRAP.md) for the current source contract
and outstanding release/installed-harness acceptance.

| Component | Implemented behaviour |
| --- | --- |
| `tendril-host` | Native Windows broker; SQLite metadata and retained job results with WAL and full synchronous commits. Native Windows service mode is available. |
| `tendril-endpoint` | Outbound connection, local execution/files and an atomic JSON journal under a single-runner lock. Windows service mode, Ubuntu systemd deployment and Termux launch helpers are provided. |
| `tendril` | Broker initialization, enrollment tickets, device listing, job submission/retrieval/cancellation, revocation and MCP startup. |
| `tendril-mcp` | Local stdio tools: `devices`, `exec`, `files_read`, `files_write`, `files_stat`, `files_list`, `transfer_upload`, `transfer_download`, `transfer_status`, `session_status`, `job`, `cancel`. Transfer tools exchange paths and bounded metadata; transferred file bytes stay out of model context. `transfer_status` observes transfer progress and `session_status` lists live terminal sessions; the latter does not open or control a terminal. |
| `tendril-dashboard` | Protected localhost browser workspace for devices, retained jobs, commands, small files and cancellation. An owner-protected launcher establishes the browser session; broker credentials stay server-side. |
| ADB route | The same endpoint executable runs on the controller under the account owning the existing paired ADB connection. It exposes only `exec` with a fixed device serial and `adb-shell` profile. |
| `tendril-enroll-csr` | Submits a public endpoint CSR using a protected operator-side enrollment ticket, then writes the public signed reply. |

The endpoint transport is bidirectional gRPC over TLS 1.3. Protocol `0.1` carries JSON matching the Go protocol types inside protobuf `BytesValue` messages. It is not a generated protobuf model for every request field. After enrollment, the client certificate binds its common name to the device ID and its organizational unit to the route.

The broker binds its device listener to an explicit private IPv4 address and restricts peers to configured private or loopback CIDRs. The client API uses authenticated HTTPS on loopback; the shipped client requires `127.0.0.1`. MCP has no network listener. Deployment also requires inspecting the effective firewall and listener boundary. No WAN route, public proxy or public DNS exposure is part of this MVP.

There is one local operator credential, stored in a protected file. This operator can enroll, submit and revoke. Enrollment fixes each device route's execution profile and allowed capabilities; the broker and endpoint check the requested device, route, profile and capability. There is no multi-user role system or per-command approval queue. An administrative profile supplies the authority of its actual OS account, including unrestricted execution. Filesystem confinement is not claimed.

Revocation is enforced immediately on the broker side: the device's live stream is terminated at revoke, every later handshake refuses that identity, new submissions are refused, and non-terminal jobs are reconciled in the same operation — queued work that never dispatched becomes `cancelled`, and dispatched or running work becomes `outcome_unknown` because the broker can no longer observe its result. Revocation cannot reach inside the device's OS: a process already running keeps running, and if the identity is refused on reconnect its real outcome may never arrive. Certificate validity is enforced by mTLS at each handshake, so an expired endpoint certificate (issued for three months) cannot reconnect; active credentials renew in flight during their final 30 days. Expired credentials require explicit re-enrollment. Enrollment pins the public key and generation, so superseded certificates cannot reconnect or renew. Existing installations require the explicit public-certificate migration in [Hardening](HARDENING.md).

## Enrollment and configuration

Endpoint configuration includes `broker`, `server_name`, `ca_file`, `cert_file`, `key_file`, `state_dir`, `name`, `route`, `profile` and `capabilities`. File and state paths must be absolute and local to that endpoint. Enrollment fills `device_id`. The optional `token_file` contains only the enrollment token; it is removed after successful completion. Protect configuration, keys, tickets, journals and retained results with OS permissions; do not commit them or place service state on a shared project drive. Enrolled capabilities come from `exec`, `files.read`, `files.stat`, `files.list`, `files.write`, `transfer` and `terminal`. The `transfer` capability grants resumable uploads and downloads; `terminal` grants interactive terminal sessions on supported routes.

For a new Android enrollment with `route: "termux"`, `profile: "termux-app"`
and no `device_id`, omitting `capabilities` (or setting it to `null`) selects
the standard shell/files preset: `exec`, `files.read`, `files.write`,
`files.list`, `files.stat` and `transfer`. The broker persists these grants and
the signed enrollment reply supplies them to the endpoint configuration. An
explicit list is authoritative: a restricted list stays restricted, and an
empty list is rejected. Other routes/profiles and enrollment with an existing
`device_id` still require explicit capabilities. Upgrading does not expand
existing device grants. This preset does not grant Android storage permissions;
all file access remains subject to the Termux application's actual OS rights.

Enrollment tickets expire after 15 minutes and bind to one CSR. A retry with the identical CSR recovers the same certificate rather than allocating another device. The endpoint generates and persists its private key locally. It trusts an operator-provisioned broker CA and verifies the server name. The current client certificate lifetime is three months; automatic renewal is implemented for the active enrolled key and generation. CA rotation remains separate work.

For direct enrollment, supply `token_file` through a protected installation channel and start the endpoint. For Android or another installation where the authorization should remain on the operator host, use the public CSR flow:

```text
tendril-endpoint -config <absolute-endpoint-config> -prepare-enrollment
tendril-enroll-csr -broker <private-host:port> -server-name <TLS-name> -ca <CA-file> -csr <public-CSR> -ticket <protected-ticket-JSON> -out <public-reply-JSON>
tendril-endpoint -config <absolute-endpoint-config> -complete-enrollment <absolute-public-reply-JSON>
```

Preparation writes `enrollment.csr` beside the configuration and reuses the exact existing key and CSR. Only the public CSR and signed reply need to cross the installation bridge. Completion verifies the CA, key, device binding, route and profile before saving the certificate. It does not require exporting a private key or serving a token over HTTP. See the [Android provisioning guide](../scripts/android/README.md) for the temporary loopback/USB bootstrap and its cleanup.

An ADB configuration additionally requires absolute `adb_path`, a fixed `adb_serial`, `profile: "adb-shell"` and only the `exec` capability. The bridge uses the existing loopback ADB server and checks the selected device before execution and periodically while connected. It reports the Android shell's actual UID/account, architecture and model. ADB and Termux remain distinct routes; permission failure never selects the other route automatically. A shared logical device ID is an explicit enrollment choice following installation identity checks. An emulator serial or network address alone is not a permanent device identity guarantee.

Alternatively, opt into `adb_wireless_serial` in place of `adb_serial` for a
normally paired wireless device. The bridge requires one private TLS-service
advertisement and its GUID in the local ADB pairing registry, verifies the
hardware serial, and dispatches through the selected transport ID. This does
not enable debugging or pair devices. The optional native Android recovery app
is separate from that route. See [Android persistence](ANDROID_PERSISTENCE.md)
for configuration, the same-account registry requirement and acceptance limits.

## Build and operate

Dependencies are pinned in `go.mod` and `go.sum`; the module minimum is Go 1.26.0. The lab builds used Go 1.27.3. From the repository on Windows, this builds the native commands:

```powershell
.\scripts\build-windows.ps1
```

The [Windows build helper](../scripts/build-windows.ps1) uses the GUI subsystem for the host, endpoint, MCP adapter, dashboard and tray so background startup does not allocate a console window. The CLI and CSR utility remain console applications. MCP still communicates through its inherited stdin/stdout pipes. Use `-GoExecutable <go.exe>` when Go is not on `PATH`, or `-Command tendril-tray` for one component; do not replace packaged background binaries with a generic `go build ./cmd/...` output.

Build the Ubuntu endpoint with `GOOS=linux`, `GOARCH=amd64`, `CGO_ENABLED=0`, targeting `./cmd/tendril-endpoint`. Android delivery uses a real Android PIE binary, not a renamed Linux binary. The Android helper supports `arm64` and `amd64` and uses NDK r30 (30.0.16248370), an API 24 target and cgo for Android's native DNS resolver:

```powershell
.\scripts\android\build-android.ps1 -GoExecutable <go.exe> -NdkRoot <NDK-root> -Architecture arm64
```

Initialize a new broker once, then run the resulting `host.json`. These placeholders must be replaced with the intended private host, allowed subnet and protected absolute paths:

```text
tendril init -state <host-state-directory> -listen <private-host:port> -server-name <TLS-name> -allow-cidr <private-CIDR> -out <client-config-file>
tendril-host -config <host-state-directory>/host.json
tendril enroll -config <client-config-file> -file <enrollment-spec-JSON> -out <protected-ticket-JSON>
tendril-endpoint -config <absolute-endpoint-config>
tendril devices -config <client-config-file>
tendril submit -config <client-config-file> -file <request-JSON> -wait 10s
tendril job -config <client-config-file> -id <returned-job-ID> -wait 10s
tendril cancel -config <client-config-file> -id <returned-job-ID>
tendril-mcp -config <client-config-file>
```

An enrollment specification contains `name`, `route`, `profile` and `capabilities`; optional `device_id` attaches an additional route to an already enrolled logical device. A request supplies `request_id`, `device_id`, `route`, `profile`, `operation` and `timeout_ms`. Execution adds `executable`, literal `args`, optional `cwd` and environment overrides. File operations supply an absolute `path`; writes also require explicit `write_mode: "create"` or `"replace"` and content. JSON byte fields use base64; MCP file writes accept UTF-8 text. The CLI fills an omitted protocol version and requires a request ID.

Use the returned job ID to observe an existing operation. Reusing the same request ID and identical request returns that job; different content under the same ID conflicts. After an ambiguous submission, recover using the original request ID and payload. Generating a new ID can execute a second operation. MCP errors preserve the recovery IDs, including when its short wait loses the broker connection.

The authenticated `GET /v1/jobs` endpoint returns a `JobList` envelope containing `jobs`, `total`, `offset`, `limit` and global `counts`. It supports exact `device_id` and `route`, a state filter (including the `active` and `attention` aggregates, where `attention` selects precisely the states reported by `counts.attention`), a nonnegative offset and a limit of 1–100 (default 50). Summaries are ordered by creation time then job ID, newest first, and contain bounded metadata and captured-byte counts without request content or output bytes. Full records remain at `GET /v1/jobs/<id>`. This envelope supersedes the initial bare-array response from PR #21; deploy the matching broker and dashboard together. See [Dashboard](DASHBOARD.md) for startup and browser authorization.

Windows service entry points use `-service` alongside `-config`. The [lab installation guide](../scripts/lab/README.md) documents the operator scripts, state ACLs and platform supervision. These helpers are specific pilot tools, not general-purpose installers. The ADB bridge must run under the account with the intended existing pairing access.

## Execution, durability and limits

The broker persists a request before dispatch. The endpoint persists `accepted` and then `starting` before invoking the OS. It retains job identities for deduplication. Commands and file writes share one ordered lane. One additional read-only lane handles `files.stat`, `files.list` and `files.read`; at most two durable jobs execute at once. Reads can observe a file while a command or write changes it, so callers requiring a post-write snapshot must await the mutation first. This does not authorize arbitrary commands to overlap. Cancellation and update drain track every active job. Queued expiry is observed even while a lane is busy. Reconnection sends retained records before accepting new dispatch; it never deliberately re-executes a retained job. A recovered `starting` or `running` record becomes `outcome_unknown`. A recovered `accepted` record fails as not started. The implementation does not claim exactly-once arbitrary side effects or reattachment to an old execution process.

New requests to an offline route are rejected by default; silent queueing is not offered. A request may opt in explicitly with `queue_if_offline`, optionally supplying `queue_ttl_ms` (up to 24 hours; the broker default is the same two minutes). An opted-in job is durably stored and dispatched on the route's next connection. Its start deadline is its queue expiry: an expired queued job ends `expired` with an explicit "did not start" error and can never execute afterwards, verified by filesystem inspection of a queued `touch` that remained absent after reconnection. A queued job can be cancelled while the route stays offline; the cancellation travels with the job on reconnect. An admitted job has a two-minute start deadline, enforced by the endpoint before first execution. A potentially dispatched job remains unresolved until reconciliation rather than being declared unexecuted merely because the broker lacks its acknowledgement. The execution timeout is 100 milliseconds to one hour; the client wait is separate and does not cancel the job.

| Resource | Current limit and behaviour |
| --- | --- |
| Serialized request | 512 KiB. |
| Captured stdout plus stderr | 256 KiB combined. Excess is drained and discarded; `truncated` is explicit. Bytes are preserved without assuming UTF-8. |
| Small-file content | 256 KiB for read/write. Oversized reads fail. |
| Directory listing | First 256 entries; truncation is explicit. There is no continuation beyond this retained subset. |
| MCP output view | Up to 4,096 bytes per content/output channel per page; directory pages contain at most 50 retained entries. CLI JSON preserves captured bytes losslessly. |
| Full job records | 1,000 full results and a 128 MiB logical serialized-record budget per broker admission pool/endpoint journal. The broker includes the new request and reserves 2 MiB per pending/new result. Under pressure it atomically compacts eligible completed broker results before admitting work; active and unknown effects remain protected. SQLite/WAL and filesystem overhead are additional. |
| Compact broker receipts | At most 100,000 receipts and 32 MiB of serialized metadata plus indexed identity/hash fields, shared by ordinary and recovered history. Original job/request IDs, payload digest, terminal outcome, identity and sequence survive full-output reclamation for the existing retention window. Receipt exhaustion refuses admission; it never silently forgets an unexpired request to make room. |
| Compact endpoint receipts | Separate 100,000-record / 32 MiB pool. Only fully acknowledged, resolved terminal results compact under pressure, after broker `journal_receipts` negotiation. Endpoint receipts retain the original request for digest validation plus terminal metadata and the original result digest. Full-result limits do not change. |
| Recovered broker history | A separate pool of at most 1,000 records and 128 MiB for authenticated endpoint history missing from a restored snapshot. These records cannot dispatch work. Nonterminal observations remain `outcome_unknown` with `recovery_pending` until a later retained result arrives; they are not swept while pending. Admission to this pool does not consume the normal new-work allowance. |
| Endpoint record validation | At most 1,536 KiB serialized JSON, bounded identity/result metadata and 8 KiB error text. |
| Broker backup and restore | Online store snapshot plus CA/keys/config in one archive (`tendril-host backup`/`restore`); restore preserves the CA and request history, rebases the state path and creates a fresh broker ID; endpoints require a deliberate authority switch, and retained request IDs do not re-execute. A per-state-directory OS lock refuses two brokers on one directory; across hosts each broker announces a persistent `broker_id` and endpoints refuse a CA that changes identity unless `allow_broker_change` is set — a deliberate, verified switch. |
| Signed update manifests | Ed25519-signed version/expiry/artifact manifests verified and staged by `tendril update keygen|sign|verify|fetch`; expired, untrusted, tampered and downgraded releases are refused. Applying the staged binary through the service helpers and independent recovery remain manual. |
| Resumable transfer | Upload and download in 64 KiB chunks with nonnegative 64-bit file sizes; at most 20 unfinished transfers at once, with no fixed completed-history count. A private, disk-backed client queue can hold larger batches and resumes with stable request IDs. The existing 24-hour transfer expiry releases endpoint staging. Downloads pin size and content hash at open and fail `TRANSFER_CHANGED` if the source moves underneath them. After a broker restart an upload's recorded offset can lag the last acknowledged chunk by up to 4 MiB and the resume replays that window. Files over the previous 4 GiB limit require updated clients, broker and endpoint and have not yet been validated end to end. |

Updated endpoints retain changing stdout/stderr snapshots during execution at most once per second, plus the final result. The combined 256 KiB capture bound and byte-preserving encoding remain unchanged; silent or program-buffered output cannot provide progress. Accepted/start/finish timestamps are optional observational metadata, not execution authority; older brokers can omit them and clock skew limits cross-host timing comparisons. A recovered unknown outcome never invents a finish time. Independently sequenced output chunks remain outside this implementation; interactive terminals exist on Unix and Windows routes (`tendril terminal`, #10; sessions are not durable and never replay), while live exec output chunking remains unimplemented. Further admission fails explicitly when capacity fills: the broker holds at most 64 terminal relays across all devices. A close request does not immediately free a slot: endpoint closure must be observed and the poller must drain the close. A periodic worker requests closure after the configured idle interval (default 30 minutes); the control record remains until endpoint completion and a subsequent drain or bounded retention interval. The broker sweeps at startup and every six hours: eligible settled records and compact receipts older than `retention_hours` (default 720 hours) expire. Remaining full results can be compacted independently within the normal and recovered pools. Admission also compacts on demand, so exactly 1,000 completed full results do not stop new work. Reclamation and admission commit together. Active jobs, `outcome_unknown`, pending recovery and update acceptances before their dispatch deadline cannot be reclaimed. Endpoint journals apply their own negotiated acknowledgment-gated compaction, described below.

Compaction returns `history_pruned: true`, the original terminal outcome, `truncated: true` and `RESULT_PRUNED`; full request arguments/content and captured output are unavailable. Same-request retries still return the original job ID, changed payloads still conflict, and endpoint replay is validated against a retained record digest without rehydrating output. `GET /v1/jobs` includes full records and receipts. `GET /v1/jobs/capacity` / `tendril jobs -capacity` separates normal full-record accounting from compact receipts. Protected count, projected bytes and receipt exhaustion have distinct `RESOURCE_LIMIT` reasons. Only age expiry ends broker request-ID retention; never deliberately reuse an old ID. Deleting an endpoint journal to make room discards independent deduplication evidence and remains unsupported.

When restored history collides with a retry of the same request, only a matching, never-issued placeholder can be replaced by the original endpoint job ID. Its retry ID remains a durable lookup alias. A different request or possibly issued collision fails `RECOVERY_REQUEST_CONFLICT` without acknowledging the record; preserve the endpoint journal and reconcile it explicitly. Neither recovered history nor its alias permits execution replay.

Endpoint pressure reclamation uses the existing runner lock rather than acquiring
it recursively. Each eligible full record is atomically replaced with a receipt
before its space is reused; persistence failure stops admission. Unknown outcomes
do not age away. Endpoints with receipts reject older brokers explicitly. Brokers
recover missing receipts into their existing receipt pool, retaining alias and
request-ID fencing. An incoming receipt cannot discard a retained full result.

Online requires completed replay plus authenticated traffic within 90 seconds.
Device reads and disconnect detection never renew `last_seen`. New commands,
terminal sessions and transfer operations use the same freshness boundary.

The transfer list is filterable by `device_id`, `route`, `direction` and `state` (exact states plus the `active` and `attention` aggregates, with paging) and always carries `counts` over all retained transfers regardless of filters. A staged record past its expiry reads as `expired` in both the list and the single-record view, while the stored record and the broker's lazy-delete path stay as they were. Aborting a transfer deletes its record, and no current path stores a `failed` transfer, so `attention` is reachable today only through the expiry reading.

Retained history can be selected by caller request ID and inclusive whole-second created-time `since`/`until` bounds; malformed or inverted bounds are refused.

Output snapshots are retained at completion, and `tendril job -id <id> -result-dir <dir>` writes them to disk as owner-only files exactly as captured (no re-encoding, no added newline), with a summary naming the declared encoding and truncation state; an unsettled job is refused rather than written as an empty file;

Completed broker history reaching the full-result cap does not stop new commands. Compact receipts preserve the original job ID, payload digest and outcome. They explicitly mark full request/output bytes unavailable (`history_pruned`, `truncated`, `RESULT_PRUNED`). The CLI refuses `-result-dir` export from a receipt; updated MCP marks it as an error so missing output cannot be mistaken for a fresh successful execution. History and request-ID lookups include receipts. Broker deduplication and endpoint replay protect independently; re-execution requires neither store to retain usable matching evidence. Their observation-based retention windows each default to 720 hours.

Further admission fails explicitly when capacity fills: the broker holds at most 64 live terminal relays, and a closed session keeps occupying one of those slots until a poller drains its close (an abandoned session is reaped by the idle sweep, `session_idle_seconds` in `host.json`, default 30 minutes), so closing a terminal without polling is not an immediate capacity release. The refusal carries the accounting behind it: slots held, how many of those are closed terminals still waiting for a poller to observe the close, and the idle bound that eventually reaps them. The live list deliberately hides draining entries, so a short list is not proof of free capacity; `GET /v1/sessions/capacity` (also `tendril sessions -capacity`) reports capacity, in use, awaiting drain, available and the idle timeout before the ceiling is hit. `request_id` is UNIQUE in the broker store, so `tendril jobs -request-id <id>` and `tendril job -request-id <id>` resolve at most one record: a lookup that finds nothing refuses and names both possibilities (never submitted here, or swept) rather than reporting an empty success.

Native execution receives literal argv without an extra shell. Scripts must name their interpreter and appropriate native flags. The Windows implementation starts the process suspended, assigns a Job Object, then resumes its initial thread. Cancellation observes Job Object termination; launches through external services remain outside that scope. Ubuntu/Termux use a POSIX process group; descendants that create another session or group can escape it. SIGTERM/normal service stop requests cancellation and waits. A hard endpoint crash can leave Unix work unsupervised; the recovered result remains unknown. A cancellation that no endpoint has confirmed yet is its own countable, selectable set (`state=cancelling`, `counts.cancelling`): a request on record for work that has not settled, including queued work for a device that is away, and it drains when the endpoint reports an outcome. Retained history rows carry the endpoint's own `termination` statement, bounded like other display text, so a process whose stop was observed and a settled job with no statement are distinguishable without fetching each record.

ADB executes only through the configured host ADB binary and selected serial. Each remote argument is quoted for the Android shell. Environment and working-directory overrides are rejected on this route. Stopping the ADB client does not prove that the Android command or descendants stopped: deadline/cancellation after dispatch returns `outcome_unknown`. A successful shell exit also does not by itself establish that an Android activity became visible.

File reads reject obvious nonregular objects, and listing requires a directory. Create-only writes use exclusive creation. Replacement uses a staged file, flush and rename. A replacement may carry an `expected_sha256` precondition (64 lowercase hex digits): the endpoint hashes the current file immediately before staging and renames only on an exact match. A mismatch, or a missing target with a precondition, ends `FILE_CONFLICT` and leaves the file untouched; the precondition is rejected at submission when combined with create-only or malformed. The check is observe-then-rename, not a hard file-identity compare: a concurrent write completing between the hash check and the rename can still be overwritten, and the current content hash is reported in the conflict error so callers can re-read and retry. New Unix files use mode `0600`; Windows files inherit directory ACLs. Old ownership/ACL metadata is not promised to survive replacement. In-flight filesystem calls can block in the OS, so filesystem timeout/cancellation is not a hard latency guarantee for network or kernel I/O. Race-resistant path confinement, patches and deletion/move tools remain unimplemented. Native terminal backends and a Windows user-route installer exist with the verification limits in the handover.

Large transfers use broker-mediated 64 KiB chunks under the `transfer` capability instead of the 256 KiB inline write. `tendril upload` streams a file into the endpoint, which stages it under its own state directory, where the staged file size is the authoritative resume offset. Re-running an upload with the same `-request-id` resumes from the recorded offset; the endpoint adopts staged bytes by transfer digest after an endpoint restart, ignores replayed chunks below the staged offset and rejects gaps. Finalization verifies size and the declared source SHA-256, then applies the same create-exclusive or replace-rename guarantees as `files.write`; a failed finalization keeps the staged bytes retryable until the 24-hour transfer expiry, and expiry also releases endpoint staging. The broker keeps durable transfer records for dedup, resume and expiry, acknowledging each chunk only after the endpoint confirms it. If the broker itself restarts, the recorded offset may lag the last acknowledged chunk by up to 4 MiB; resuming replays that window and endpoint idempotency covers it.

Platform finalization depends on where the target lives. Same-volume placement is atomic (exclusive hard-link for create, rename for replace). Because staged bytes live in the endpoint's state directory, a target on a different volume — a secondary Windows drive or Android shared storage under Termux — cannot link or rename to it; the endpoint then streams the staged file to a temporary file beside the target and moves it in one same-volume step. That cross-volume placement is explicitly not atomic: peak disk usage doubles for the file, the create-conflict check races (TOCTOU), a crash mid-copy leaves a `.tendril-copy-*` temporary instead of a half-written target, and shared-storage (FUSE) rename behaviour follows the FUSE implementation rather than a hard atomicity promise. A read-only or unwritable target volume fails explicitly and keeps the staged bytes retryable. Quotas and partial files: at most 20 active transfer records per broker, files up to 4 GiB, and a 24-hour window during which staged upload parts and `.tendril-part` downloads persist before expiry cleanup.

`tendril download` pulls a regular endpoint file through the broker as raw bytes. The endpoint pins size and content SHA-256 at open; the client pulls into a `.tendril-part` file and re-running the same `-request-id` resumes from the partial bytes. Finalization re-verifies the source is unchanged (a mid-transfer source change fails explicitly as `TRANSFER_CHANGED`); the CLI then hashes the local file against the pinned value and places it using an exclusive hard link, preserving any target created during the transfer. Filesystems without hard-link support fail safely and retain the partial file. MCP transfer tools and live progress views are implemented. Successful finalization receipts remain recoverable through the original expiry; see [Hardening](HARDENING.md).

## Evidence and remaining work

The integration run has completed real stdio MCP write/execute/readback operations on the Windows endpoint, Ubuntu endpoint and physical Android Termux endpoint. A Windows-to-Linux-to-phone workflow produced a persisted Android report that was also visually inspected. On the Android emulator, repeat submission and reconnect recovered one original invocation rather than duplicating it. These are reported integration observations; the detailed identities, local evidence and limitations belong in the verification log, not in public example configuration.

Native Windows checks additionally observed literal Unicode/special arguments, raw output bytes, nonzero native exits, output overflow drainage and termination of a real child process. Focused persistence checks cover conflicting request identities, uncertain crash recovery, file-create conflicts and enrollment binding. Such checks support the integration evidence and do not establish unattended reliability across every supported OS version.

The installed broker was restarted during a real Ubuntu job after the MCP client closed. A new client recovered the original completed job; identical resubmission returned the same ID and the persisted invocation ledger contained one start and one completion. Native Codex also called `mcp__tendril__devices` directly and observed every enrolled route. Real Windows/Ubuntu deadline checks observed stopped child heartbeats. The visible phone report was inspected after an initially denied file URI was corrected through a granted content URI.

On the final physical-phone build, Termux execution and report readback succeeded with the screen off and the phone locked. Its original screen timeout was restored. A real shell plus `sleep` child was cancelled and both were independently observed absent. On the emulator, SIGKILL of the endpoint during a running job recovered the original result as `outcome_unknown`, with exactly one invocation in the target ledger. Its bounded surviving child finished naturally; this does not establish reattachment or continued endpoint supervision after the crash. Temporary Android bootstrap facilities were removed. The final broker, Ubuntu endpoint and Windows endpoint builds were deployed, and the ADB scheduled task owned by the pairing account was Running with one endpoint process.

Deep Doze, unplugged idle, Wi-Fi changes, physical-phone force-stop recovery and reboot recovery remain unverified lifecycle cases. The physical phone's Termux:Boot installation was blocked by Play Protect; the emulator accepted the add-on, but installation alone does not prove reboot recovery. The physical phone currently needs Termux opened and its launcher run after restart or force-stop. Signed-update tooling, automatic certificate renewal, broker backup/restore and acknowledged endpoint-journal retention are implemented with the operational limits in the handover. CA rotation and production installers remain future work. Desktop tray and emulator notification work are described in [Presence](PRESENCE.md); physical-phone rollout is a separate acceptance step.
