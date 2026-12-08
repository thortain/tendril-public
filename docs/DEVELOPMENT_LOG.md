# Tendril development log

> Historical record: earlier issue numbers refer to prior development and are not links to a current public tracker.

Record meaningful product changes, their issues, observed evidence and remaining limitations. Deployment-specific identifiers and personal operational history are excluded. GitHub owns current work status.

## 2026-12-08 - Management address resolution

Management setup could reject a controller hostname that resolved to private
IPv4 alongside unusable IPv6 link-local addresses. The dialer now skips only
those link-local IPv6 answers and validates all remaining answers before any
connection; other public or unsupported answers remain fail-closed. Focused
resolution, fallback and rejection tests, sanitized setup errors and a packaged
setup drill passed. A local candidate also completed installed pairing and a
receiving harness MCP health check. Release publication remains separate.

## 2026-12-03 - Separate co-located Windows update managers (#13, #183)

Allow an endpoint installation manager to use its own fixed service name when a
controller manager already owns the legacy name. Configuration validation limits
the alternate name to this role, and the bootstrap installs distinct service
metadata and recovery actions. Existing defaults remain compatible.

Focused Windows updater and endpoint tests and a disposable service fixture passed.
A signed installed endpoint update completed and the next check reported current.
Crash and stale-heartbeat recovery were exercised in process tests, not injected
into the installed endpoint. A hosted Windows run exposed noncanonical temporary
test paths; the fixtures now resolve short-name paths and those regressions pass
locally, including when the test executable itself uses a short-name path. Full
hosted CI on the corrected tests remains pending. Updating the independent
installation-manager binary through this workflow remains open under #13.

## 2026-11-29 - Preserve operator ownership during elevated setup (#204)

Live initial pairing under an elevated human-user token exposed the difference
between token user and default file owner. Strict state validation correctly
refused group-owned temporary credentials before publication. Windows now creates
new state files with explicit user ownership and a restricted ACL, relative to the
held directory handle, refusing reparse traversal and existing names. Existing
credential owners and ACLs are never changed by this path.

Native management tests and vet passed. Private state creation/replacement and
exclusive publication also passed under an elevated human-user token; the
ordinary unprivileged test remains in platform CI. Corrected management
preview.207 still requires full platform qualification and installed workflow
verification. The previously published v0.1.14 native components passed both
approved platform runs and the controller/endpoint update workflow; its bundled
management preview.205 is affected by this elevated-pairing defect.

## 2026-11-29 - Repair release qualification failures (#204, #13)

Windows candidate CI exposed a race between candidate process creation and the
updater probe deadline. Replaced the unsynchronized Process access with
context-owned execution and reap. A separate queue failure showed completed
transfers abandoning their receipts after ten seconds of local database
contention. Persistence now finishes before dispatcher cancellation/lock release,
without reducing SQLite durability or changing request identities.

Focused Windows update and queue tests passed. Added regressions for an expired
probe before launch, an unresponsive child, and a completed transfer that waits
through cancellation and eleven seconds of database contention, then survives
reopen without re-dispatch. Full platform CI and installed workflow verification
remain release gates.

## 2026-11-29 - Bootstrap operator management from local enrollment (#204)

Added the GitHub receiving-agent setup entry point, explicit controller-side
management grants and a native mTLS management transport sharing the existing
private listener. Operator credentials use independent keys and durable pairing;
renewal, grant revocation and source re-enrollment are checked separately from
endpoint execution permission. The controller token and endpoint key remain in
their original trust scopes. Windows setup discovers the service configuration,
installs the console/MCP together and merges only Tendril through Codex's CLI.

Verified real TLS refusal and revocation, actual endpoint execution/result
recovery, renewal and persisted authorization after reopening broker state.
The built Windows package completed install and repeat setup with actual stdio
MCP in disposable directories. An isolated actual Codex profile retained its
unrelated settings/comments and was unchanged on repeat registration. Relevant
Go regression suites and vet passed. These checks do not establish a production
rollout or a fresh Codex conversation/desktop WebView on an installed remote
computer. Release publication and those live acceptance steps remain required;
existing releases through v0.1.13 lack the feature. No production service,
network, antivirus or enrollment changes were part of this source work.

## 2026-11-25 - Native supervisor recovery (#183)

Added owned-child heartbeat recovery, crash retry backoff and a bounded durable
recovery summary. Network loss and healthy long jobs do not trigger process
replacement. A watchdog recovery has crash semantics; interrupted operations
remain unknown rather than being replayed. Windows supervisor/installation
services apply and verify native SCM restart policy, with explicit operator
stops excluded. No scheduled task or reboot action was added.

Verified real child exits and a deliberately stalled heartbeat, endpoint
admission/restart invariants, protocol filtering, service stop/error behavior
and vet. A disposable native Windows service recovered from both a killed
process and a reported failure and remained stopped after operator Stop.
Linux cross-build succeeded; Android lifecycle and a long fleet soak remain
outside this acceptance evidence.

## 2026-11-23 - Show release discovery on click

For #135, the device and broker controls share one progress display. A click
immediately shows discovery, a current installation ends with **No updates
found**, and an available release shows the manager's observed stages. The
browser drill exercises a signed fixture install and a repeat check with a lost
reply. Controlled broker receipts cover slow polls, a newer release, a current
installation and a declined request.

## 2026-11-23 - Update reconnect during a large journal replay

The #183/#192 installation path now supports signed snapshots, private mTLS
distribution and independent management of installed service binaries. The
local dashboard can update the Windows broker under its existing operator
session. Tests cover capability switching, request deduplication, private
release retrieval, file rollback and recovery of the original receipt.
See the installation release contract for migration and qualification.

The release publisher can also promote prebuilt signed assets with the pinned
public key and a trusted CLI. It creates the serving copies inside the release
directory so the broker keeps its read access after the next manifest switch.

For #183 and #192, added progress reporting during authenticated journal replay
and published connection-state changes immediately. The supervisor extends its
reconnect deadline only on fresh acknowledgement progress from the expected
child. Clock-controlled tests cover successful replay beyond a minute, stalled
replay, and rejection of duplicate, stale and mismatched reports. Installed
supervisors from before this change still enforce the fixed deadline.

## 2026-11-18 - Operator sessions and in-place desktop recovery

For #18, replaced the fixed eight-hour management cookie with server-enforced
idle and overall deadlines. Added in-place recovery, Windows lock and Hello
reauthentication, explicit browser logout, and optional named OIDC sign-in.
The private listener, broker grants and endpoint software retain their existing
boundaries. The session tests cover active and idle clocks, revocation, ticket
isolation and a signed MFA flow through a disposable HTTPS issuer. Packaged
browser and native WebView2 checks kept the same job open after credential
loss, revoked the pre-lock cookie and observed zero broker writes. Physical
Windows Hello and a production identity provider require operator acceptance.

## 2026-11-17 - Compact console and observed update progress

Related to #135 and #18. Added bounded supervisor stage/byte telemetry, a single
Update action, stage-based progress, durable browser recovery references and
compact icon/info controls. Completion still requires the authenticated final
result; older or stale telemetry never produces simulated percentages. Removed
introductory and repeated button-description copy. Normal updates still stage
before draining and preserve active work, identity, signatures and rollback.
Native tests, vet and targeted progress/refusal checks passed. A real Windows
browser update preserved an active command, matched the signed installed bytes
and provenance, and recovered the same request across reload and lost reply.
Info disclosures, mobile layout and script-error checks passed. Installed package
hashes and saved settings were verified; a fresh native-window visual check
remains open. See [Update experience](UPDATE_EXPERIENCE.md).

## 2026-11-17 - Independent console update control

Extends #135 with an authenticated supervisor connection on the existing device
listener, explicit native-Linux stalled-agent recovery and a manual-only policy.
Typed requests keep existing grants, signed-feed pins, immutable request IDs,
rollback and reconnect checks. Unknown outcomes fence execution; recovery
preserves retained request evidence and refuses unresolved work or live children.
Inventory exposes Update, confirmation and separate updater availability.
The local native suite passes, including recovery refusal, mTLS target binding,
revocation, duplicate delivery and reconciliation coverage. The real Windows
browser install/lost-reply drill passed. An unprivileged Linux fixture reproduced
the old 1,000-record admission stall, preserved every original request identity,
applied the signed candidate through the independent supervisor, and executed a
new command afterward. Manual-only policy left old bytes untouched before the
explicit request. The installed Windows desktop console subsequently recovered
an already-stalled native Linux endpoint through its independent supervisor;
the signed build, preserved journal identities, reconnected route and new Tendril
commands were verified. Hosted CI did not start under the account billing/spending
restriction. See [the acceptance record](CONSOLE_RECOVERY_ACCEPTANCE_2026-11-17.md)
for exact source identities and platform limits.

## 2026-11-17 - Desktop management and shared dark appearance

Related to #18 and #12: added a Windows WebView2 management application around
the existing dashboard, using a bundled loopback-only companion and the shared
CLI ownership handshake. The per-user package preserves operator configuration,
uses literal process arguments and hidden children, and contains its companion
in a Windows Job Object. There is no native script bridge or AI dependency.

Both interfaces now default to dark mode with an optional light theme. Live
desktop checks exposed and corrected the native connection-status label and
the installer's unnecessary ACL rewrite on upgrade. Native builds, contract
checks and dashboard tests passed. Live inventory/history, saved appearance
after reopening, anonymous API rejection and owned-child cleanup were observed.
The broker was not restarted. See [desktop management](DESKTOP_MANAGEMENT.md)
for scope and remaining release/acceptance limits.

## 2026-11-16 - Independent CI and installed-agent delivery contract

The repository audit identified that main pushes omitted hosted Linux/lab checks
and assumed an external controller. #194
restores unconditional Windows/Linux native and lab coverage for all source
events. Existing test steps, deadlines and check names are unchanged. External
worker configuration is optional; deployment-specific repository links and run
history have been removed from the portable CI documentation.

The delivery contract now explicitly requires conventional installed agents,
Windows `.exe` guided setup, Linux packaging and an Android APK, with unattended
deployment through the same installation engines. It records existing native
services/MCP/CLI separately from unfinished packaging, Android native runtime
and receiving-harness acceptance. Those delivery gates remain open under #12,
#131 and the Android roadmap.

Focused MCP contract, rejection and credential-free export tests passed. YAML
event-selection checks reproduce the prior exclusion and confirm standalone
coverage without changing test commands; the drill inventory and documentation
checks passed. Hosted execution and real installer/harness qualification are
separate evidence and are not claimed by this source audit.

## 2026-11-16 - Portable repository scope

Generalized personal wording in historical validation notes and made the
infrastructure boundary explicit for builds, product code and PR/issue text.
Runtime behavior and CI gates are unchanged. Tracked-text and diff checks passed.

## 2026-11-15 - Bounded endpoint history and truthful availability

#192: Reproduced the capacity-path
mutex deadlock with a bounded failing test, then replaced recursive locking with
locked reclamation. Atomic result-to-receipt replacement preserves original
request binding, result digest, sequence and retention timestamp. Reconciliation
handles full/compacted broker history and restore aliases without dispatch.
Receipt exhaustion and persistence failure refuse new work. Unknown outcomes
remain retained even after the ordinary replay window.

Online status and command/terminal/transfer admission now use fresh inbound
traffic; silent streams expire instead of renewing their apparent availability
on API reads. The full Go suite, vet, dashboard tests, real child invocation
ledger and local authenticated reconnect regression passed. Installed deployments,
signed release publication and physical Android recovery remain separate gates.

## 2026-11-10 - Place setup-action scratch on the CI work volume

#190: Private Linux CI exhausted
OS `/tmp` in `setup-go`, before the source entrypoint
could select the work volume. Runner registration now sets `TMPDIR` and
`GOTMPDIR` in the systemd service so setup actions inherit the same scratch
directory as builds. The pre-job hook verifies its location, writability and
filesystem, then refuses jobs when either filesystem lacks free bytes or inodes.
Existing completion cleanup and the private runner identity remain in place.

Installer and generated-hook syntax checks pass. The idle runner's accumulated
private temporary storage was reclaimed through its normal service shutdown;
service readback confirms the new scratch variables and preserved registration.
No reboot was performed. Full Linux coverage completed after this repair, but
GitHub then rejected artifact upload because its separate storage quota was
exhausted. The control workflow now retains verified source/checksum archives
locally: latest three, at most 512 MiB total, 128 MiB each, seven-day expiry on
subsequent jobs. Job summaries retain archive hashes. Tests cover archive bytes,
pruning, interrupted writes and rejection of corrupt, oversized or symlinked
inputs; test failures are not suppressed. Exact-source workflow reruns and their
persisted source statuses are the acceptance evidence tracked in #190.

## 2026-11-05 - Reclaim completed history without forgetting request identity

#188, related to #7. Admission
retains the 1,000 full-record / 128 MiB bounds and compacts eligible settled
results in the same transaction as a new job. Bounded receipts preserve original
request/job IDs, payload and record digests, terminal outcomes and alias lookups.
Active, unknown, recovery-pending and unfinished update evidence stays protected.
Failures distinguish protected count, pending-byte reservations and receipt space.
History includes receipts, capacity has an authenticated CLI/API view, and pruned
output is explicit. MCP differentiates a definite admission refusal from an
ambiguous transport response. The existing retention drill now checks continued
execution at capacity and single-execution retry after compaction/restart.

Focused native Windows broker/client/CLI tests passed. Transport and installed
acceptance are separate gates; private runtime evidence is excluded from source.

## 2026-11-04 - Include binary transfer in new standard Termux enrollments

Related to #5. Android's standard
`termux-app` enrollment now defaults omitted or null capabilities to shell,
small-file operations and resumable `transfer`. The operator can still specify
an exact restricted list. Empty lists, other routes/profiles and re-enrollment
without explicit capabilities are rejected; existing grants are not expanded.
Both the broker record and endpoint config receive the enrollment's grants.

Validation passed for the broker, endpoint, client and protocol packages and
the native Windows fixture builds. A disposable public-CSR enrollment completed
real mTLS/API transfers in both directions for a 1,048,593-byte binary with
matching hashes. An explicitly read-only enrollment denied transfer. Restarting
the fixture broker and endpoint preserved the identity/grants and allowed a
fresh matching download. These are desktop transport checks using the Termux
route/profile; Android filesystem permission checks and existing-phone rollout
remain unverified. No production service, installed grant or access boundary
was changed. The broader #5 acceptance issue remains open.

## 2026-11-01 - Keep private CI build scratch on the checked work volume

The trusted Linux run for merged b2cb27b failed during compilation with no space
left on device under `/tmp`, before the regression suite could run. Its dedicated
work volume had capacity, but Go's default scratch ignored that placement. The
Linux entrypoint now sets TMPDIR and GOTMPDIR to the existing writable RUNNER_TEMP.
This reuses job-owned storage and cleanup; it changes no service, disk, privilege
or network boundary. Actual private-worker completion remains the acceptance gate;
hosted success is separate evidence.

Run 41284629058 on `5496e66` subsequently completed compilation and the earlier
drills, confirming the scratch placement. The retention fixture then refused to
start without an undeclared `sqlite3` CLI. Its existing Python SQLite module now
also handles scalar queries and parameterized ageing against the existing scratch
store. All retention/replay/capacity scenarios remain; no product or worker
configuration changes are part of this follow-up. Trusted-main validation is
pending the fixture merge.

## 2026-11-01 - Reliability integration merged and feature queue accounted for

PR #174 merged as `b2cb27bb35080208c55aed32583cdb300696dbce` after both
final-head hosted runs (41283010074 and 41283014276) completed native Windows,
Linux, packaging and live drills. The original feature PR heads are retained as
ancestors; older stack entries are closed as included/superseded. The native
Windows SCM fixture observed failed-start diagnostics, automatic recovery and
clean operator stop without reboot. The controller was upgraded to clean 0.1.6
from b2cb27b with unchanged identities/configuration and retained jobs; both native
routes completed new read-only commands with independent durable readback.
Details are recorded in #153; future-boot and broader platform/harness acceptance
are not implied.

The author subsequently merged #176 as `3f7d8d8`. This follow-up preserves
that result and both development-log histories; only temporary-storage placement
and current evidence documentation remain in its diff. The inventory baseline
and missing-list refusal were checked on the combined tree.

## 1 November 2026 — Strict path guards no longer reject macOS test fixtures

Three unit tests passed on the CI images and failed on a macOS dev host - two in `internal/dashboard`, one in `internal/presence` - all stopping at "dashboard state path is unsafe: symlinks and unexpected file types are not allowed". Cause: the fixtures built their state directories from `t.TempDir()`, which on macOS sits under the `/var` symlink, so the strict guard inspected an ancestor chain that legitimately contains a symlink.

**The fix is test-side only, and deliberately so.** The repository already carries the idiom for this: `tempRoot` in `internal/dashboard/private_test.go` and the same helper in `internal/broker/broker_test.go`, resolving the temporary root through symlinks so the guard sees the real location. Those three tests simply were not using it. Switched the five affected call sites (one in `devices_test.go`, one in `diagnostics_test.go`, four in `presence_test.go` across three lines) and added the same commented helper to `internal/presence`.

**Boundary kept, and stated publicly before editing:** `internal/dashboard/private_unix.go` and its broker twin were not touched - the symlink rejection is an intended safety guarantee, not the bug. `git diff --name-only` after the change lists only three `*_test.go` files.

**Evidence.** Whole suite green on macOS: 12 packages `ok`. Control: reverting just the `devices_test.go` line reproduces `devices_test.go:151: dashboard state path is unsafe...` and restoring it clears the package again, so the fixture path - not a weakened check - is what changed the outcome. Claimed scope first on the pull request that introduced the tests, per the coordination note.

## 2026-11-01 - Retain terminal completion behind a congested endpoint stream

Final integration review found that the endpoint still used the two-second
best-effort advisory channel for a terminal's final frame. Its process could
be gone while the broker remained closing forever. Completion now retains its
bounded endpoint slot until it is queued or the old connection ends. A focused
regression holds the queue past that former drop deadline, then verifies ordered
output and the native exit reason; a disconnect releases the pending worker.
Native terminal lifecycle checks remain part of final integration CI.

## 2026-11-01 - Integration drill evidence and observed ConPTY completion

The combined branch completed hosted native checks and live Linux drills in run
41282292783 at a94ff85, including idle PTY process cleanup and retained reasons.
A parallel Windows fixture timed out before observing its child, not during
close. Its startup/close deadlines and failure output now distinguish those
phases; the pending-output-read regression waits for the actual closed frame.
Source integration and installed rollout remain separate gates; see the dated
integration review for exact evidence. No host reboot is part of this work.

## 1 November 2026 — Combined reliability completion

Integrates the feature stack through `fe3b64a` with main `2fd5440`, preserving
both contributors' commits and stronger identity/restore boundaries. The combined
CLI retains job/transfer paging, caller-request lookup, captured-byte export,
terminal diagnostics and the dashboard/MCP/notification/update/Android work.

For #153, both listener binds now precede readiness, private-address availability
has a bounded same-address retry, startup/stop checkpoints are reported, operator
stop remains successful, error history rotates, and controller install/update
helpers enable and verify reported-failure recovery. A disposable native SCM
drill covers partial startup, recovery observation and clean stop without reboot.

For #10/#154, pending closes retain control and retry busy delivery; periodic idle
cleanup requests endpoint termination; completed output and reason survive until
drain or bounded expiry. Linux job-control groups sharing the PTY session are
included in cleanup, and the endpoint observes exit before completion. Closing
sessions stay visible in the dashboard. Regression tripwires that asserted the
old orphaning/data-loss behavior now assert the corrected contract.

The combined Windows Go suite, vet and dashboard state checks passed locally.
Native SCM, Linux subprocess/PTY, hosted platform checks and installed rollout
are tracked separately in [the integration record](INTEGRATION_REVIEW_2026-11-01.md).


## 1 November 2026 — The inventory gate names its own blind spot

The drill-inventory check compares four descriptions, and its README side is tied to one paragraph's wording. Against a branch that predates that paragraph it reported `readme=0` and then dumped every drill name as "absent" - misleading, because the failure was the parser, not the documentation. It now emits one explicit violation ("could not find the named drill list ... absent or reworded (parser limitation, not necessarily a documentation defect)") and skips the name dump, so the real signal is not buried.

**Evidence.** Baseline on `main` unchanged: `all four descriptions agree on 18 drills`, exit 0. Against the older-wording README from a stacked pull request, the gate now prints the single blind-spot message and still reports the other sides it can compare. The three original controls (drill dropped from the CI list, from the README list, backlog word changed) still exit 1 with their expected messages - re-run after the change, not assumed. A fourth control feeds a non-README file and gets the blind-spot message, so the new branch itself is pinned.

## 1 November 2026 — The drill suite now checks its own descriptions agree

Four places describe the drill suite: the scripts in the tree, the `for d in ...` loop in `.github/workflows/native.yml`, the named list in `scripts/lab/README.md`, and the spelled-out count in `docs/BACKLOG.md`. They have drifted before and nothing enforced agreement - I had been re-comparing them by hand each session, which is the same class of manual invariant that fails quietly. `scripts/lab/inventory-check.sh` now compares all four and runs as a CI step before the drill loop; it reports which description disagrees and never repairs one.

**Evidence.** Baseline on the current tree: `all four descriptions agree on 18 drills`, exit 0. Four negative controls, each isolating one cause, all exit 1 naming the right side: a drill removed from the CI list -> "tree has entries absent from ci: identity-lifecycle"; one removed from the README list -> "...absent from readme: mcp-stdio"; the backlog word changed -> "says 'seventeen bash drills' while the tree holds 18"; an empty file list -> the vacuity check fires rather than the gate passing on nothing. Controls were only meaningful after the baseline went green: the first control run "failed" for reasons caused by two bugs in my own parser - the README paragraph is hard-wrapped across lines and a BSD `sed` regex had unbalanced parens - so those four results proved nothing and I discarded them.

**Limits.** The gate compares descriptions of the suite; it does not run anything, and a drill that is listed everywhere but broken is still only caught by running it. The CI step is additive inside the drill job, so it inherits that job's condition (it does not run on a push to the default branch, where the drill lane is skipped by design).
## 1 November 2026 — Drill port allocation now probes the address family the drills bind

The remaining item on #166: `lab_ports` probed free ports on `127.0.0.1` and handed them out, while device listeners bind the **drill interface**. It now probes the wildcard family and prints what it allocated - `lab_ports: allocated … (probed free on 0.0.0.0 wildcard; probe-then-close is not atomic)` - so a later bind failure can be correlated with the port handed out, and the residual race is stated on the record instead of implied away. No retry loop was added: silently re-allocating on collision is how a genuine allocation conflict disappears from the evidence.

**Evidence:** every drill and `lab-common.sh` parses (`bash -n`), and two of the eighteen were re-run locally end to end with unchanged window counts (restore-fencing 7, terminal-sessions 21). The full eighteen run on both CI drill lanes, which is where the other sixteen are actually exercised - this shared helper is used by all of them.

## 1 November 2026 — A service no longer claims Running before its listener is serving

#153's incident shape - Windows believing the service was up while the client API was absent - came from `cmd/tendril-host/service_windows.go` posting `StartPending`, spawning `run`, and posting `Running` unconditionally. The reason it could not be fixed at the handler alone is structural: `broker.Open` binds nothing; the device listener is created inside `(*Host).Serve`. The broker now calls an optional `Host.OnReady` once that listener is bound and being served, `cmd/tendril-host` closes a channel from it, and the Windows handler waits on it before claiming Running - reporting the failure, or a named readiness timeout, to the startup-failure sink instead of reporting success.

**Evidence.** The waiting decision lives in a portable, build-tag-free `waitReady` so all three outcomes are pinned by tests that run on **both** CI operating systems: ready-then-start, startup failure surfaced with its original error text, and the bound elapsed with no failure (which the caller names as `startup readiness timeout` rather than retrying silently). The signal firing in a **real broker process** is asserted by the terminal-sessions drill, which greps the live host log for `listeners ready: device …, client API 127.0.0.1:…` - the same rehearsal style T9 already uses for the idle-bound announcement. Drill window count unchanged at 21; gates green (8 packages ok, vet native and `GOOS=windows`, `gofmt -l` silent, verbs unchanged, non-service start still exits 1).

**Limits, stated.** Readiness covers the **device listener**: the loopback client API is served in parallel, so if that bind fails it arrives as a reported error moments after Running - the comment in `Serve` says so rather than implying both are gated. The `Execute` wiring itself is Windows-only source: compile-verified here and built by the Windows CI job, **not** driven by any test, because there is still no disposable native service fixture (#153 bullet 4). No reboot or installed-host observation was performed, and `FAILURE_ACTIONS_ON_NONCRASH_FAILURES` remains untouched in the install/update helpers.

Superseded in part by #174 (`b2cb27b`), recorded here rather than by rewriting the entry above: readiness now covers **both** configured listeners, a private interface that appears late is retried only for address-not-available on the same address within the service-control deadline, a partial bind is released rather than reported as ready, startup progress is published as service-control checkpoints, and a disposable service-control registration exercises the real service code. So "the device listener only" and "no native service fixture exists" describe the state at #171, not current main - see `internal/broker/startup_test.go` and `internal/broker/listen.go`.

## 1 November 2026 — A broker that never started now leaves a trace too

#153's incident shape was a service that reported exit code 1 with no client API and no surviving explanation. The startup-failure sink covered `run` returning an error; it did **not** cover failing to reach the service control manager, which never runs the broker at all - so that case still left no durable trace, because a service has no console. It is now written to the same sink with the prefix `service control manager:`, which keeps it distinguishable from a broker that started and then stopped.

**Evidence:** `go build` and `GOOS=windows go build`/`go vet` all clean, both native test packages `ok`, `gofmt -l` silent, and the non-service path unchanged (`tendril-host -config missing.json` still exits 1 and writes no sink - that path has a console).

**Limit, stated:** the wiring lives in the Windows service branch and cannot be exercised without a service manager, so it is compile-verified here and built by the Windows CI job rather than tested. The sink's own content rules (error text survives, UTC timestamp, bounded write, clean stop writes nothing) stay pinned by `cmd/tendril-host/service_failure_test.go`. This is not the disposable native service fixture #153 asks for.

## 1 November 2026 — A restore drill that cannot bind now says so

#166 was a port collision wearing a fencing message: `restore-fencing-drill.sh` reported `restored copy R2 never answered its API` for a broker that never got a listener. The drill now classifies the log: `could not bind its listener (port collision on the rehearsal network)` when the log says `address already in use`, and the original wording otherwise - including when the log is missing entirely, because guessing a cause is worse than naming the symptom.

**Evidence:** the classifier was extracted from the drill and exercised directly - collision log, slow-start log, missing file - and the mutant that replaces the `grep` with `false` was detected. The first attempt at this test produced a **false pass**: the function extraction had silently yielded an empty file, so the "mutant detected" line came from `why_not_up` not existing at all. It only looked right after the extraction was checked (8 lines) and the mutant run was guarded by `type why_not_up`. Two earlier tooling failures were also mine, not the repo's: BSD `cat` has no `-A`, and a BSD `grep` character range I wrote was invalid.

## 1 November 2026 — The terminal-sessions drill now rehearses an attach that loses its device

`scripts/lab/terminal-sessions-drill.sh` gained window **T10**. It opens a session through `tendril terminal -device … -route lab`, lets the shell echo a line into the transcript, `kill -9`s the endpoint, and then waits for the **attach** to exit on its own - nobody sends an attach a goodbye. It asserts three things: the attach noticed through its poll loop alone, the bytes already delivered stay in the transcript file, and the loss is named on stderr with `SESSION_LOST: device stream ended`.

Two findings worth recording. The verb takes `-device`/`-route` and opens its **own** session - there is no attach-by-id - so the window exercises the shape an operator actually uses. And the reason reached the CLI through the **broker's synthesized end frame**, not through the `sessionEndNote` path added for #162; the variable `endpointSaid` was therefore misleading and is renamed `endExplained`, since a dead endpoint cannot explain anything and the frame may be the broker's own account.

**Control, and what it proved:** silencing `sessionEndNote` (return `""` unconditionally) left T10 **green** - so this window pins the operator-visible outcome, not the note specifically. The note path stays pinned only by `cmd/tendril/session_end_test.go`, which no external rehearsal can reach; the drill comment says so rather than implying otherwise. A negative control result is still a result: it tells the next reader which path the drill protects.

## 1 November 2026 — A terminal that dies without an explanation now gives one

#154 found that the broker can decide a session is over
before any poller has seen an end frame: `pollSession` computes `closed := s.closed || sawTerminal` and then
deletes the entry, so the last 128-frame page can be the last thing a client ever receives. The remedy added a
`reason` token beside `closed` in the poll reply - but the controller client decoded the reply without it, so
`tendril terminal` still printed nothing and a device whose stream vanished was indistinguishable from a shell
the operator exited cleanly. `internal/client.SessionPoll` now carries that token, and the attach loop prints
`session ended without an account from the endpoint: <token>` on stderr - stderr because the transcript on
stdout must stay byte-clean - and stays silent when the endpoint already accounted for the end or the close
was ordinary.

**Evidence:** the client table test gained a case whose reply carries
`"reason":"SESSION_LOST: device stream ended"`; control: keeping the field but returning `""` failed exactly
`TestSessionPollKeepsTheShedCount/the_broker's_own_reason_survives_decoding`, so the passthrough is pinned
rather than incidental. `cmd/tendril/session_end_test.go` pins the three CLI states (reason with no endpoint
account; endpoint already explained; ordinary close stays silent). All eight test packages ok locally, with
`go vet` native and `GOOS=windows`.

**Limits:** no live drill window yet asserts the note end to end - the terminal-sessions drill exercises the
REST and CLI surfaces around sessions but not an attach whose device stream dies mid-poll, which is the
condition this note exists for; that window belongs on the drill branch with its own control. The token text
itself is unchanged, so any consumer already reading `reason` from the API is unaffected.

## 1 November 2026 — A stopped broker now leaves a reason behind, not just an exit code

#153 reported an installed Windows controller whose broker
stayed offline after a restart: the service handler in `cmd/tendril-host/service_windows.go` threw away
whatever `run` returned and answered the service control manager with `false, 1`, so Windows recorded the
generic "Incorrect function" and the originating bind, file, database or configuration failure was
unrecoverable after the fact. The reason is now written to a **startup-failure sink**: one bounded file
(4 KiB) named `tendril-host-startup-failure.log` beside the operator's config - a directory the service is
already known to read - carrying an RFC3339 UTC timestamp and the error text, and never the config bytes
themselves, which hold enrollment material. An ordinary stop writes nothing, because a sink that fills with
clean-shutdown noise stops being evidence.

**Evidence:** `cmd/tendril-host/service_failure_test.go` pins the four properties that make the file usable -
the originating error survives into it, the timestamp is UTC, a nil error writes nothing, and the write is
bounded (control: removing the truncation fails exactly `TestStartupFailureSinkIsBounded`), and that the sink
path can never resolve onto the config file it sits beside. Those tests run on the Linux and Windows CI jobs
because the helper is portable code. `GOOS=windows go build` and `GOOS=windows go vet` prove the handler
wiring compiles with the reporter.

**Limits:** the *wiring* inside `Execute` (Windows-only source) is compile-verified here and exercised by the
Windows CI build, not by a test - there is no disposable native service fixture yet, which is this issue's own
later acceptance bullet. Nothing in this change proves restart policy: `FAILURE_ACTIONS_ON_NONCRASH_FAILURES`
lives in the PowerShell install/update helpers and was deliberately left to their owner, so a reported failure
may still not trigger a restart until that flag is configured and verified. The startup-readiness item
("do not report Running before the listener is ready") is also untouched: claiming it without a service
fixture would be exactly the unverified claim this repository's instructions forbid. No installed host was
touched, no broker rollout, no reboot, no new listener.

Superseded in part by #174 (`b2cb27b`): the operator-visible startup diagnostics are now bounded and rotating (a 64 KiB log plus one backup) rather than a single append-only file, and startup releases partial binds and retries only address-not-available on the configured private address. The properties pinned by `cmd/tendril-host/service_failure_test.go` still hold, and a disposable service-control registration now exercises the real service code - so the missing-fixture limitation recorded above no longer applies to current main.

## 1 November 2026 — Dedicated trusted Linux CI

Added repeatable worker provisioning/registration, an unprivileged Linux coverage
entry point and a small durable controller. The worker belongs only to the
private CI control repository; PR/Windows workflows remain GitHub-hosted with
their existing check names. Trusted main pushes move Linux coverage to the
private worker; manual dispatch retains full hosted fallback. The controller
keeps source-management credentials
outside the build VM and reports results on exact trusted main SHAs. No branch
protection or public-network exposure was added.

The worker has bounded CPU/memory, a separate work disk, read-only source
staging, job cleanup and a restricted egress policy. Guest reboot recovery, a
diagnostic Actions job and the full Linux suite were observed on the dedicated
worker. The full suite took 5m01s for checks and 5m22s
for the job, with a measured service peak of 1.49 GiB. Build artifact hashes and
embedded source revisions were verified after downloading them from GitHub.
A real bundle-permission failure produced a failed source status and exposed
the need for setgid inheritance on the staging directory; provisioning now
enforces it. See
[Self-hosted CI](SELF_HOSTED_CI.md) for operating instructions and the completed
validation record. Hosted native Windows/Linux jobs subsequently recovered and
passed on the implementation PR. Physical hypervisor reboot verification
remains a separate limitation.

Cache eviction was checked under the real unprivileged worker identity with
read-only nested files and an administrator-owned parent. It clears contents
while retaining the cache root, which the worker cannot delete and recreate.

A post-merge manual fallback run exposed that push and dispatch events shared
a concurrency group: a new main push cancelled the fallback. Concurrency now
includes the event type so operator fallback and routine push checks proceed
independently.

## 31 October 2026 — Job history gained a created-time window

Related issues: #7 (durable job records and their observation), #6 (controller-side surface).

Two operator questions had no bounded answer: "what settled during the incident window?" and "is this record gone because it never ran, or because retention swept it?" Both need a time range, and the retention contract already says the sweep is time-based, so the history page needed the same axis. `GET /v1/jobs` gained `since` and `until`; `tendril jobs -since/-until` passes them through.

Bounds are **inclusive at whole seconds**, deliberately the same normalization the history ordering already uses (`substr(created,1,19)`): RFC3339Nano text sorts a trailing `Z` above a decimal point, so a filter that compared raw strings would put a record on one side of a bound and the page order on the other side of it. That constant is now defined once (`createdSecond`) and reused by the ordering expression, so the two cannot drift apart. An offset in the bound is accepted and converted to UTC, so an operator can write their own local time; comparisons are between instants. An inverted window is refused (`until is before since`) rather than answered with an empty page that reads as "nothing happened then"; a malformed bound names the expected form. `counts` stay global under a window, which is what makes "swept versus never submitted" checkable: compare the window total against the store-wide count.

**Evidence.** Unit fixture uses records at `10:59:59.4`, `11:00:00.5`, `11:00:01`, `11:00:02.5` and `11:00:09` so sub-second placement is the subject under test, not an accident: `since=11:00:00` must include the `.5` record, `until=11:00:02` must include `11:00:02.5`, and the window's first row must be the newest under the same normalization. A `+10:00` bound must give the identical page. Composition with a device filter leaves global counts at 5. Refusals: inverted window, `since=2026-10-31` (date only), `since=yesterday`, month 13, `until=11:00:00`, an empty value, and a trailing junk offset; near-miss key spellings (`start=`, `from=`, `since_utc=`, `Since=`) refuse as unknown parameters. The live section of `scripts/lab/jobs-history-drill.sh` bounds around the run (±10 minutes) so it is not guessing at the clock, and uses far-past/far-future windows as deterministic empties:

```
ok: window covering the run returns all 5 jobs with global counts intact
ok: far-past and far-future windows answer empty without touching the counts
ok: an offset-bound window matches the UTC window and composes with paging
ok: inverted window and malformed bound refuse with their reasons
```

Controls: comparing raw RFC3339Nano text instead of the normalized second dropped the `.5` record from the unit window (`until window total 1 want 2 ([t-early])`) — the exact drift the shared constant prevents; making `since` exclusive (`since window total 3 want 4`); deleting the inverted-window check, which the drill caught by answering instead of refusing; and formatting the bound in local time instead of UTC, which surfaced as a spurious `until is before since`.

Two of my own errors are worth recording. The fixture first asserted 3 rows for `since=11:00:00` when the inclusive bound correctly matched the `11:00:00.5` record — the test caught the expectation, not the code. And a drill assertion read `$D/inv.err` although the drill's own `hist()` helper redirects stderr to `$D/hist.err`; the check was void until it failed for the right reason under the inverted-window mutant.

**Limits:** the drill covers window behaviour over live records but cannot exercise sub-second boundary placement — live records are always more than a second from a ±10-minute bound — so that half rests on the unit fixture alone. Verified on a POSIX lab endpoint; no Windows controller run. `counts` remain deliberately unwindowed; a windowed count would be a different question and is not implemented.

## 31 October 2026 — A job can be recovered from the request id the caller already holds

Related issues: #7 (durable job reconciliation and output replay); builds on the history surface from [#129]/#143 and the CLI verb from #145.

The recovery rule this repository states out loud — never resubmit an ambiguous mutation with a new request id, because reconnection replays records rather than execution — had no lookup behind it. `tendril job` took only the broker's job id. An operator who lost that id after a disconnect, a crashed terminal or a scrolled-away submit had the request id they chose, and nowhere to use it.

`GET /v1/jobs?request_id=<id>` now filters on the `request_id` column, which the schema already declares **UNIQUE** — the same key the submit path deduplicates on, so a lookup resolves to at most one record and cannot be ambiguous. The test pins that structural fact rather than assuming it: storing a second record with the same request id fails, and the fixture total is re-read afterwards to confirm the rejected write changed nothing. `tendril jobs -request-id <id>` prints that page (global counts untouched), and `tendril job -request-id <id>` resolves the record and then does what `-id` always did. `-request-id` is the flag the submit path already used for exactly this key, so no new flag was introduced. A miss is a refusal naming both honest possibilities — never submitted to this broker, or swept by the retention window — with no record printed; ambiguity, which the schema forbids, refuses by listing the ids rather than picking "newest", because silently choosing a different operation than the one asked about is the worse failure.

**Evidence.** Broker test: exact lookup among two records that share device, route and state (the case where the request id is the *only* discriminator), composition with `device_id`/`route`/`state` as AND, counts invariant, unknown id returning an empty page rather than an error, and refusals for `requestid=`, `Request_id=`, empty value, control characters and a repeated key. CLI helper test: one match, zero matches (message must contain both explanations), and multiple matches (must name both ids and must not suggest a pick). Client transport test extended: `request_id` with a space and an `&` must round-trip, and the request must carry exactly six parameters. `scripts/lab/jobs-history-drill.sh` grew a recovery section on its live five-job fixture:

```
ok: request-id lookup resolves exactly the record the submit returned, counts intact
ok: single-record recovery by request id reaches the same job
ok: unknown request id refuses, naming both explanations and printing nothing
ok: typoed filter spelling refuses at the CLI instead of returning an empty page
```

Controls: dropping the broker's WHERE clause failed the unit test (`request-id lookup: {…Total:3…}`) **and** the live drill (`request-id lookup returned 5 rows for a request id the schema keeps unique`); accepting `requestid`/`req_id` as aliases failed the near-miss check; removing the control-character validation accepted `req%01x`; and removing the client's `q.Set("request_id", …)` failed the transport assertion.

One control misfired in a way worth recording: the client control reverted with `git checkout --` while the feature edit was still uncommitted, so it discarded the feature rather than only the mutation. The drill's own build step caught it (`unknown field RequestID in struct literal`) instead of reporting a false green — the same class as an earlier revert trap, and the habit that fixes it is committing before mutating.

**Limits:** verified against the lab broker and endpoint in the drill, and in unit tests. Not covered: a Windows controller session (same code path, no platform-specific behaviour), and the retention *deletion* half of the miss message — the drill cannot age a record out inside a CI run, so "swept" is an explanation the CLI offers, not one it demonstrated.

## 31 October 2026 — An unconfirmed cancellation became a number you can ask for

Related issues: #7 (durable job records and their observation), #6 (controller-side surface).

The contract says cancellation is a request until the final result and native process state establish its effect. Nothing in the history surface let an operator ask *which* jobs were still in that state. After pressing cancel on a runaway job you could list active work and open records one by one looking for `cancellation_requested`, and a queued job for an offline device sat invisibly in the same position — requested, unobservable, unreported.

`GET /v1/jobs` gained `state=cancelling` and `counts.cancelling`, both backed by **one SQL fragment**: cancellation recorded **and** the job not yet settled. A settled job leaves the set whatever its outcome. That boundary is deliberate and seeded on purpose: a job whose endpoint died becomes `outcome_unknown` with a cancellation on record, and it belongs to `attention`, not to `cancelling` — the broker will not claim a cancellation is outstanding when the endpoint is gone. `tendril jobs -job-state cancelling` needed no new flag or client field: the existing state token already carries aggregate names, which is the point of making the broker the only filter.

History rows also carry `termination` now — the endpoint's own statement about how the process ended, bounded to 512 characters by the same projection rule that keeps a 100-row page inside the client response cap. Previously that string existed only inside the full record, so a list could not distinguish "observed stopped" from "settled with nothing observed".

**Evidence.** Unit fixture (seven jobs) pins counts `cancelling 2 / active 3 / attention 3`, the page matching its own count, every row carrying a recorded request and an unsettled state, device composition with global counts untouched, the crashed-and-cancelled record excluded from `cancelling` while keeping its termination statement, empty-vs-absent semantics, the 512-character bound over a 2000-character endpoint string, and refusals for `cancellingg`, `Cancelling`, `cancellling`, `canceling`, `canelling` and a trailing space. `scripts/lab/jobs-history-drill.sh` adds a deterministic live case: the endpoint is killed, work is queued with a long TTL, cancel is requested, and the aggregate is then a fact about stored state rather than a race window —

```
ok: outstanding cancellation: page == counts.cancelling (1), still queued, no fabricated outcome
ok: cancelling aggregate drains once the endpoint reports the outcome
ok: list view carries the endpoint's termination statement: POSIX process group; descendants that create another session/group are outside scope; observed stopped
```

Controls: removing the filter branch (`cancelling page 0 but counts.cancelling 2`; live `outstanding-cancellation page held 0 rows`), zeroing the count column (`Cancelling:0`), dropping the settled-state condition (`Cancelling:4` unit, live `page held 2 rows` — the drill caught it at the page level because the already-cancelled job from an earlier case also carries a recorded request), lowercasing the state value server-side so `state=Cancelling` was accepted, and removing the projection bound (`len 2000`). The branch was rebased from a deeper stack onto `feat/cli-jobs-history` before opening, and the whole gate set plus the drill were re-run after the rebase rather than trusting the pre-rebase run.

**Limits:** lab-verified on a POSIX endpoint. The Windows half (Job Object termination wording in `termination`) is not exercised here; only the POSIX statement appears in the live evidence. The dashboard does not yet render `counts.cancelling`, so the number is API/CLI only. No issue status claimed.

## 31 October 2026 — Controller CLI gained job history, filtered by the aggregate it advertises

Related issues: #6 (the controller-side agent loop through MCP **and CLI**), #7 (durable job history), #129 (the attention aggregate).

The CLI could open a terminal, list devices, sessions and transfers, submit and cancel a job - but it had **no history verb**. Asking "what actually failed on that device" from a controller session meant opening the dashboard or the MCP adapter, and the operator-facing triage line added to [OPERATIONS](OPERATIONS.md) had no command behind it. `internal/client` gained `ListJobs`, and `tendril jobs` pages retained history with `-device`, `-route`, `-job-state`, `-limit` and `-offset`. `-job-state` is deliberately named apart from the existing `-state` (host state directory) because the CLI uses one flag set per verb. The filter accepts the exact states plus the `active` and `attention` aggregates, so the CLI can ask the same question the summary card answers.

`ListJobs` is written as an honest transport: only the filters actually supplied are sent (so broker defaults apply), a zero limit is omitted rather than sent as page size zero - which would have replaced the default with an invalid request - values go through query escaping instead of string splicing, and no local state validation exists, so a near-miss token arrives as the broker's own `400 unknown job state` instead of a client-invented message. Four controls confirm those assertions can fail: always sending every parameter, splicing the query unescaped, adding client-side validation, and dropping a legitimate limit of 1.

`scripts/lab/jobs-history-drill.sh` (fourteenth CI drill; this branch adds one to main's thirteen, and the queued drill PRs take the eventual total to seventeen) runs **five live outcomes** - succeeded, failed, timed_out, cancelled, and an offline-queued job past its TTL - and then checks the page against the broker's own counts: the attention page total must equal `counts.attention`, every row inside the aggregate, the succeeded job absent, and all four attention outcomes present; the raw authenticated API must return the same total, so the CLI cannot be quietly filtering locally; a one-row attention page must still report the aggregate's own total, which a post-paging client-side filter cannot produce; global counts survive filtering and paging; and `attantion` must refuse rather than return an empty page. The TTL case needed the endpoint reconnected **after** the deadline elapsed: expiry is closed by the endpoint's durable ledger on redelivery, not by a broker timer, so work whose device never returns stays queued by design. Two drill controls: deleting the broker's aggregate branch fails with `attention page total 0 but counts.attention 4`; making the CLI withhold the token fails with `attention page total 5 ...`.

**Limits:** stacked on the attention-aggregate branch (#143) because the token does not exist on `main` yet - the first drill run refused `state=attention` for exactly that reason, which is the assertion working. This is CLI/API rehearsal over a synthetic lab endpoint; the dashboard's Needs-attention shortcut is unchanged here, and no installed pilot host was touched.

## 31 October 2026 — Job history can be filtered to the attention aggregate

Related issues: #129 (the Devices **Needs attention** shortcut opened unfiltered history, so successful jobs dominated the list the card said was short).

The dashboard proxy passes `GET /v1/jobs` query parameters through unchanged, and the API could select one exact state or the `active` group — but there was no way to ask for the **attention** aggregate. The card's number comes from `attentionJobStates` in `internal/broker/jobs.go`; the shortcut therefore had no filter to name, and a blank filter was the only available mapping. Fixing the link alone would have left two definitions of "attention" (a SQL set and whatever the UI decided to show), which is how they drifted in the first place.

`GET /v1/jobs` now accepts `state=attention` and resolves it through the **same** SQL fragment the summary counts use, mirroring how `state=active` already behaves, and composes with `device_id`/`route`/pagination. `internal/broker/jobs_test.go` pins the property that prevents recurrence: for a fixture seeded with each attention outcome plus non-attention jobs, the filtered page's `total` must equal the global `counts.attention`, every returned row must be inside the aggregate, and each of the five outcomes must actually appear (the fixture is checked for both classes first so the assertions cannot be vacuous). Near-miss spellings (`attantion`, `Attention`, trailing space) keep refusing with 400 so a typo cannot silently select nothing.

**Controls (the test must be able to fail):** deleting the aggregate branch fails with `attention page total 0 but counts.attention 5`; replacing the shared fragment with a hand-maintained list that also contains `succeeded` fails with `total 8 but counts.attention 5`; disabling state validation fails on `state="attantion" accepted with 200`. All mutants were reverted after running.

**Scope and limits:** broker-side only. The UI change — passing `state=attention` instead of a blank filter - stays with the dashboard stack (`internal/dashboard/web/*` is claimed elsewhere); the proxy and the MCP job-list input both forward the value unchanged, so neither needed a code change. This is API-level evidence over a seeded store, not a browser acceptance run: the shortcut itself is not re-verified here, and no installed pilot data was touched.

## 31 October 2026 — A new drill measured where replay protection actually lives

Related issues: #7 (durable job records and their observation), #14 (restore/re-enroll rehearsals on pilot hosts).

`scripts/lab/retention-sweep-drill.sh` is a new CI drill. It runs live components, ages two records inside its **own scratch SQLite store** (there is no supported way to backdate a job, and the sweep keys off the stored `Updated` value; an installed broker's state directory is never touched), and restarts the broker so the startup sweep runs instead of waiting six hours. It then asserts what an operator sees: the aged terminal record is deleted and answers `job not found`; the aged **queued** record survives, because non-terminal records are never swept however old they are; a fresh terminal record is untouched; the broker logs a sweep line, and the drill greps for that line rather than inferring it happened.

**The finding is the second half.** The documents said that once a request's broker record is swept, reusing that request id is accepted as new work, and warned that deleting an endpoint ledger discards deduplication evidence. The drill shows what that warning actually protects. Resubmitting the swept request id *is* accepted by the broker again - and the endpoint's durable journal then **replays** its stored record: the job-side side-effect counter stayed at one, no second execution happened, and the record returned to broker history under its **original** job id. Only after a second sweep **plus deliberate destruction of the lab endpoint's journal** did the same request id execute a second time. Replay protection therefore holds only while *both* stores remember, and their windows are configured independently - `retention_hours` for the broker, `journal_retention_hours` for the endpoint, each defaulting to 720 hours - so whichever store forgets first opens the window. `docs/MVP.md` and `docs/OPERATIONS.md` were corrected to say that, with the drill named as the evidence.

```
ok: S1: job A ran once with a counted side effect and both terminal records are retained
ok: S2: startup sweep deleted the aged terminal record, kept the aged queued one, and refuses the swept id as job not found
ok: S3: a swept request id is accepted again, but the endpoint's own journal REPLAYS it: no second execution, and the record returns to broker history under its original id
ok: S4: with the endpoint journal gone the same request id DOES execute again: dedup evidence lives in that journal, exactly as the documents warn
ok: S5: after two sweeps the history page and its global counts still agree, and neither swept record reappears
```

Writing the drill honestly mattered more than the assertions I started with: S3 originally asserted re-execution with a new job id, which is what the prose implied. The run returned the *same* job id and a side-effect count of one, so the expectation was wrong and the code was right; the assertions were rewritten to the measured behavior, and the documents were corrected instead. History is read through the raw authenticated API rather than the CLI listing verb so this drill rehearses the storage contract without depending on any particular CLI build.

A second phase then rehearsed the **ordinary** expiry path rather than only the destructive one, closing the gap the first version disclosed: with `journal_retention_hours` set short, a fresh acknowledged record survived the endpoint restart - the setting alone prunes nothing - while an aged terminal record was pruned at startup, and once the broker window had passed too, the same request id executed a **third** time with nothing destroyed anywhere. That is the path an operator actually hits after thirty days.

```
ok: S6a: journal_retention_hours=1 did NOT prune a fresh acknowledged record: the window, not the setting, is what expires it
ok: S6b: the endpoint pruned its own aged terminal record at startup, exactly as documented
ok: S6c: with both windows passed - no ledger destroyed anywhere - the same request id executed a third time
```

Two assumptions were corrected on the way: journal records are named `sha256(job-id).json` rather than by job id, so the drill derives the name; and resubmitting straight after a broker restart drew `DEVICE_OFFLINE` because the endpoint had not reconnected yet, so the drill waits for the device rather than the API alone. The drill also asserts the journal holds exactly one record before any pruning claim, so those claims are not vacuous.

A third phase added the ambiguous case: a job killed mid-execution stays `outcome_unknown` across an endpoint restart with an invocation counter that never passed one, and once that outcome was resolved and acknowledged the endpoint record aged out while the broker still carried it.

```
ok: S7a: unresolved record present but re-stamped (2026) by broker resync - presence proves nothing here; the guard is unit-pinned, what this phase proves is S7b
ok: S7b: the job stayed outcome_unknown across the reconnect with exactly one invocation: ambiguous work is never automatically re-run
ok: S7c: once resolved and acknowledged the endpoint record ages out, and the broker still carries the ambiguous outcome with one invocation ever
```

**A control caught the drill, not the code.** The first version asserted that an aged *unresolved* journal record survives the endpoint's pruning pass. Removing the guard in `pruneLocked` - pruning on age alone - **still passed**, so the assertion proved nothing. Two reasons surfaced, both mine: the record was aged while that endpoint generation was still running, so it re-stamped the file as it acknowledged the resolution; and even with the endpoint stopped, the broker re-delivers an outstanding job's record on reconnect, which re-stamps it anyway. The phase now stops the endpoint before aging, states the journal record's state before claiming anything, and labels its own outcome: if the aged stamp is still on disk the pass really did skip it, otherwise the drill says in its own output that presence proves nothing and points at `TestJournalPruneKeepsUnackedRecentAndNonTerminal` in `internal/endpoint`, which already pins the guard three ways (fresh, unacknowledged and partially-acknowledged records all survive; only a terminal, fully-acknowledged, aged one is pruned). The live phases that carry weight are that a mid-run death stays `outcome_unknown` with exactly one invocation ever, and that a resolved record ages out of the journal while the broker still holds the ambiguity.

The **1,000-record cap** was then rehearsed in the same drill (S8), replacing the last unit-only half of the retention contract. With the broker stopped the store is filled past the bound - 4 real records, 1,006 synthetic terminal ones ordered by `Updated`, and one **queued record dated 2020** - and the restarted broker must trim to exactly 1,000 while reporting the deletions:

```
ok: S8a: store filled to 1011 records (4 real + 1006 synthetic terminal + 1 ancient queued), above the cap
ok: S8b: the sweep removed exactly 11 records to reach the cap - the 10 oldest terminal ones went, the 10 newest stayed, and the store's oldest record overall (queued, 2020) is still readable at HTTP 200
```

The synthetic rows exist to make the *selection* checkable rather than the count alone: the ten oldest must be gone, the ten newest present, and the store's single oldest record must survive **because it is unresolved** - the cap is not allowed to evict outstanding work, which is exactly when an operator needs it most. The history API's own `total` is checked against the SQLite count so the operator's view cannot drift from the store, and the ancient queued record is fetched back over HTTP rather than only counted.

Three compilable controls, each failing the invariant it targets rather than an adjacent one: deleting the trim entirely gives `the restarted broker never reported a retention sweep, so the cap was not applied at startup` (a sweep that removes nothing logs nothing, which is itself worth knowing); sorting the candidates newest-first gives `10 of the 10 oldest synthetic terminal records survived the trim`; and admitting non-terminal records as trim candidates gives `the cap evicted an unresolved (queued) record - the bound is not allowed to cost the operator outstanding work`. `docs/MVP.md` and `docs/OPERATIONS.md` now state that unresolved records survive under the cap, not only under the retention window.

The **cost** of the cap got its own phase (S9a-S9d), because the cap is not only a storage fact - it is something an operator hits. At exactly 1,000 retained records a new submission is refused, and the drill attributes that refusal honestly rather than accepting any 409: the store holds ~300 KB (nowhere near the 128 MiB logical budget) and the device is verified online, so what bound the submission is the record count.

```
ok: S9a: at exactly the 1,000-record cap a new submission is refused with RESOURCE_LIMIT: broker retention full - store 1000 records, 306630 bytes, well under the 128 MiB budget, so the count is what bound it
ok: S9b setup: 1,010 records of which only 4 are terminal - the cap cannot be met without deleting outstanding work
ok: S9c: the sweep removed every one of the 4 terminal records and stopped there, leaving 1,006 outstanding records above the nominal 1,000 cap
ok: S9d: with the store over the cap the sweep cannot free room either - a new submission is refused, and both the count bound and the 128 MiB budget share this one token, so the operator cannot tell from the message which of the two bound it
```

The exhaustion case is the part the documents had never said out loud: the trim clamps itself to the number of terminal records, so when the store is full of outstanding work **every** finished record goes and the store stays above 1,000 by design. Retention cannot rescue a broker from that state; the outstanding work has to be resolved, cancelled or left to its queued TTL. That is now stated in [OPERATIONS](OPERATIONS.md) and [MVP](MVP.md).

Two controls, and the first one is why the new phase is worth having: making the sweep give up when there are too few terminal candidates (`return 0, 0, nil` inside the clamp) is caught **only** by S9c - S8 and S9a still passed, which is how we know the new assertions add coverage rather than repeating it. Raising the admission bound to `count >= 1000000` removes the refusal and S9a fails with `the submission was not refused with the store-full token`.

**Four authoring traps in this phase, recorded because each one produced a false result before it was understood:** `sqlite3` separates columns with `|`, not a space, so `read -r CNT SZ <<<"$(sqlite3 ... 'SELECT count(*), sum(...)')"` put both values into one variable and the setup check passed on `"1000|306635"` being non-empty; the drill's `submit` helper derives its output filenames from its **tag**, and calling it `s9full` while reading `j.s9-full.err` silently read a file that never existed, which looked like "no error"; the request helper already quotes the command inside the JSON array, so passing `"echo never-run"` with extra quoting produced invalid JSON and a client-side parse error that was briefly mistaken for a broker refusal; and after **every** broker restart the endpoint needs waiting for, not just the API - S9d first failed with `DEVICE_OFFLINE` because the device had not reattached, which is the third time that same ordering assumption has been wrong in this drill family.

The 128 MiB admission budget then got its own phase (S10a-S10c), which also turned a code-reading observation into a measured one. The store is filled with 66 finished records carrying 2 MiB payloads - `store holds 66 records but 138434142 bytes` - so the record-count bound is clear by a factor of fifteen and only the budget can refuse a submission. It does, and the drill then extracts the error tokens from the count regime (S9a) and the budget regime (S10b) and asserts they are the same string:

```
ok: S10b: with 66 records (count term clear by a factor of 15) the 128 MiB budget alone refused the submission
ok: S10c: the count regime and the budget regime answer with the same token (RESOURCE_LIMIT: broker retention full), so the message cannot tell an operator which bound they hit - recorded, not fixed
```

**The controls here are a pair, because two admission terms share one response.** Raising the budget to 1 TiB is caught **only** by S10 - S9a, S9c and S9d all still pass. Disabling the count bound leaves S10's refusal standing, which is the reverse direction. That second check needed a deliberately patched **scratch copy** of the drill with S9a's assertion suppressed, because the real drill exits at its first failure and can never show a later section passing; the scratch file was removed afterwards and the real drill was never weakened. Incidental evidence that the guard is real: in the patched copy S10c printed an empty token in its message, which in the committed drill is exactly what the `[ -n "$TOKA" ]` guard refuses to accept.

**Limits:** lab-scoped on a POSIX endpoint, aging achieved by editing a record's `Updated` value in scratch state. Not exercised: Windows endpoints, the six-hour timer (the startup paths are what the drill uses), the 128 MiB budget in production-sized form (the S10 fixture is 66 synthetic 2 MiB records, not 66 real ones), and the separate `RESOURCE_LIMIT: device stream busy` path. The synthetic S8/S9 rows are storage-level fixtures inside scratch state, not jobs any endpoint executed, and the drill clears its own scratch store to construct the S9b regime. Raised rather than fixed here: one machine token, `RESOURCE_LIMIT: broker retention full`, answers both the record-count bound and the 128 MiB budget, so an operator cannot tell from the message which bound them - splitting them is a small contract change that needs the owner's call. The journal pruning condition is not drill-proven and does not claim to be - it is unit-pinned, and the drill's S7a says out loud which half it cannot resolve. The drill requires `sqlite3` and fails loudly if it is missing rather than skipping. No issue status claimed.

## 31 October 2026 — Captured job output became files instead of base64 inside JSON

Related issues: #7 (durable job records and their observation), #6 (the controller-side CLI surface).

`tendril job -id` printed the whole record, so every captured stream arrived as a base64 string inside JSON. Reading a program's actual output meant decoding it by hand — the execution-semantics drill itself carries three python helpers doing exactly that, which is a fair hint about the operator experience. The MCP adapter already renders paged text; the CLI was the surface left behind.

`-result-dir <dir>` now writes `<job-id>.stdout`, `<job-id>.stderr` and `<job-id>.content` as `0600` files under a `0700` directory and prints a summary carrying state, exit code, the declared `encoding`, `truncated`, `termination`, `sha256`, and which streams were present. Bytes are written as captured: no re-encoding, no appended newline, no UTF-8 coercion — the endpoint reported what the program emitted, and `encoding` records what those bytes claim, so binary output or a Windows code page must survive the trip. A nil stream writes nothing while a zero-byte stream writes an empty file, because "not captured" and "captured nothing" are different facts; a job that has not settled is refused with a reason and creates no directory, since an empty file for a running job reads like a clean empty result.

**Evidence.** Unit tests pin byte equality over NUL, CR/LF and invalid UTF-8; the empty-versus-nil stream distinction; refusal for `queued/accepted/starting/running`; refusal of IDs that are not safe file names (empty, `../escape`, `a/b`, `.hidden`, spaces, `;`, oversize); and owner-only modes. `scripts/lab/execution-semantics-drill.sh` adds a live section over jobs it already produces:

```
ok: result-dir: case 1 stdout written byte-exact (sha256 e7297f…), encoding named, owner-only mode
ok: result-dir: a failed job's stderr lands byte-exactly and its exit code is in the summary
ok: result-dir: a running job refuses with its reason and writes nothing
```

Controls: writing text-converted bytes (`stdout bytes changed: "a\x00b\r\nc?end"`), appending a newline (live drill: hash mismatch), dropping the settled-job guard (`state queued accepted`), dropping the file-name check (`job id "" accepted`), skipping honest-empty streams (empty stderr file missing), and mode `0644`. The last one initially **passed** its control: the test asserted the directory's mode, not the files'. That assertion was added, the mutant then failed on `job-7f3a.stdout mode -rw-r--r--`, and the live drill now checks the file mode too.

**Limits:** verified against the lab endpoint on the dev host (POSIX route) and in unit tests. No Windows endpoint capture was exercised, so the code-page case is handled by *not touching the bytes* rather than by an observed Windows run; and this is not live output streaming — output still only exists once the job settles. Two Windows specifics were found while merging this onto current main. First, `os.MkdirAll`/`os.WriteFile` ignore their mode argument on Windows, so the result directory and its files inherit the parent ACL; the owner-only assertion therefore runs on Unix only, and OPERATIONS tells the operator to put `-result-dir` somewhere already private. Second, the merge resolution first wired the new branch into the `submit` verb rather than `job` - `lines.index` found the first matching line - and unit tests stayed green because `job_result_test.go` exercises the helper directly; the execution-semantics drill is what caught it (no files, directory never created). A helper-level test does not pin verb wiring.

## 31 October 2026 — Android availability and paired wireless recovery

Issue #141 adds the native
foreground companion, fixed same-UID Termux helper, pause/boot controls and
separate agent/ADB status. Missing components recover without replacing an
enrollment or replaying work. A trusted single-use localhost ticket allows the
visible Android app to open its dashboard despite background activity limits.
The uninstaller pauses recovery before stopping the supervisor and endpoint.

An opt-in `adb_wireless_serial` selector verifies a discovered private TLS
service against ADB's pairing registry, rechecks the hardware identity and
dispatches through the current numeric transport. Pairing/debug enabling,
legacy TCP fallback and global server restarts remain outside recovery.

Live emulator validation caught and corrected Termux's distinct callback
success code and string-valued output-length field. Native foreground status,
dashboard opening, persisted pause, force-stop respect and periodic tray
recovery were observed. A separate acknowledged-idle stop recovered the same
endpoint identity/configuration through its supervisor with no unknown job
outcomes. Actual paired TLS reconnected after Android changed its port, using
a temporary loopback-forward/address-translation fixture for emulator NAT.
Physical Android, reboot and prolonged Doze were not exercised. Details and
reproducible setup are in [Android persistence](ANDROID_PERSISTENCE.md).

## 31 October 2026 — Simplified application logo

Issue #139 unifies the dashboard,
favicon, tray, executable and README logo around a flat green USB trident with
one leaf. Solid terminal shapes replace fine outlines; the original detailed
vine illustration remains optional. The generator now also produces both
dashboard logo files, so they cannot retain the older illustration on rebuild.

The generated mark was visually inspected at 16–128 px on light/dark backgrounds.
A read-only session against the installed dashboard substituted the new image
responses and verified desktop and 390 px layouts without horizontal overflow
or page errors. No device action was submitted. The canonical Windows package
built successfully; extracted icon groups matched the generated ICO in every
command, and GUI/console subsystem choices were preserved. Regeneration was
byte-stable. Installed binaries and signed feeds are unchanged; this is asset,
rendering and package evidence rather than a deployed icon rollout.

## 31 October 2026 — Device notifications

Issue #137 adds dashboard and MCP
notification delivery through the existing exec authority. Bounded plain text,
exact recipient-session binding, short expiry, durable local receipts and
read-only lost-reply recovery prevent stale or repeated delivery. Local desktop
IPC bridges Windows SYSTEM/Linux root endpoints to the signed-in tray without
launching consoles or adding network listeners; Android uses Termux:API.

The real Windows SYSTEM-to-user fixture exposed a process-session query permission
gap. Using kernel pipe session metadata fixed it. The dashboard then sent a
notification accepted by the native OS API and recovered a deliberately lost
reply with one submission. Draft cancellation and responsive layouts were also
checked. OS acceptance is not proof of display/read. Headless Ubuntu, physical
Android and RDP delivery are not claimed as visible-notification acceptance.
See [Notifications](NOTIFICATIONS.md) for the contract and verification boundaries.

Final review identified discovery/receipt latency that could cross the admission
deadline. The endpoint and desktop companion now carry and recheck the original
expiry at the provider boundary; notification execution timeouts are capped at
30 seconds. A focused regression verifies refusal before provider invocation
when the request is already expired or durable receipt persistence crosses expiry.

The resulting signed **0.1.5** endpoints, clean source `96765e1`, were installed
through the dashboard on Windows, Ubuntu and the emulator, with reconnection and
independent executable-hash verification. Final-build Windows and Android sends
recovered deliberately lost replies without another submission; Android's
notification manager retained the exact tagged text. Installed stdio MCP tool
discovery and same-job recovery were also verified. Ubuntu reported no user
graphical session, so native Linux display is unverified. Existing supervisors
and Android status companion were retained. Temporary test listeners/tasks and
artifact forwarding were cleaned up; no power transition or physical Android
operation was performed. Hosted Actions remain blocked by account billing.

## 31 October 2026 — Dashboard endpoint update requests

Issue #135 documents the
per-device typed `agent.update` flow through the existing `exec` grant. Fresh
device/route/profile/identity checks and endpoint grant enforcement bind the
request to the configured signed feed and pin; arbitrary URLs, paths, keys and
commands are not request inputs. Offline requests are refused without queueing
or reconnect replay. The terminal job acknowledgement records acceptance only;
the linked durable supervisor attempt supplies `updated`, `up_to_date`,
`failed` or `unknown` and installed-inventory evidence. Lost replies use
read-only history recovery. ADB is unsupported; native Windows/Linux and
configured Termux are targets. Existing signature, idle-work, terminal,
transfer, journal, rollback and reconnect gates remain, with no shutdown/reboot
requirement. Updater/controller upgrades remain explicit bootstrap operations.

The installed dashboard completed signed 0.1.2 → 0.1.3 replacement on Windows,
Ubuntu and the Android emulator, with fresh reconnections, exact clean source
`550c9ee5856eb6ded4d6b8b4dbf0c46cc5252935`, independent artifact-hash readback and
retained acknowledged jobs. The controller, supervisors and companions were
upgraded explicitly; the Linux tray binary was refreshed without starting a
desktop session. A disposable Windows browser run also recovered a deliberately
lost accepted reply without redispatch. Focused source checks support these
observations. Physical Android, offline routes and machine power/lifecycle tests
were excluded; hosted Actions did not execute because of the account billing
restriction. See the [acceptance record](DASHBOARD_UPDATE_ACCEPTANCE_2026-10-31.md).

## 30 October 2026 — Device diagnostics and supported actions

Issue #133 replaces the device row's small identity expansion with an accessible
details panel. It provides current route/identity/capability/build information,
recent activity and explicit read-only diagnostic collection through existing exec
grants. Native SYSTEM/root power controls and Android ADB display controls require
fresh inventory, an unchanged identity, confirmation and a short execution window.
The controller supports explicitly configured Wake-on-LAN on a local private IPv4
subnet, with protected settings and bounded receipts. Lost replies retain recovery
references; lookup does not dispatch again.

Observed: a real disposable Windows browser collected OS/uptime/resource/network
output and recovered a lost diagnostic acknowledgement with the original job;
wake settings survived a page reload; offline/read-only/revoked controls and desktop
and narrow layouts behaved as intended. A real isolated UDP receiver verified the
magic-packet bytes. The POSIX collector ran read-only on Linux and an Android
emulator, including visible Android permission limits. Focused checks cover
identity/capability/confirmation/expiry refusal, private destination validation,
settings readback and receipt deduplication. Power-transition acceptance, actual
hardware wake and installed rollout are unverified; no destructive device action,
physical Android work or installed-service replacement occurred.

Independent review reproduced a stale-poll race: an earlier diagnostic response
could replace a newer action's status and unblock its controls. Poll responses and
errors now apply only to the same panel generation, job and action. The guarded
browser drill pauses an actual diagnostic read and inserts a synthetic action
without submitting it; after the fix, the delayed reply preserves the newer job
and blocked controls. The reviewer rebuilt the dashboard and verified this path.
No power, wake or display operation was dispatched during this follow-up.

## 30 October 2026 — Portable MCP connections and receiving-agent bundle

Issue #131 adds opt-in authenticated loopback Streamable HTTP alongside the
existing stdio adapter. Both use the same official Go SDK server, tool catalog,
compact usage instructions and conservative tool annotations. Submission/wait
errors now keep recovery IDs in structured output and the JSON text fallback;
failed operations signal `isError`. Empty inventory is an array and transfer
listing accepts an omitted ID. The export command generates a handover, process
manifest and configuration snippets without reading credentials or overwriting
existing settings. Windows background builds retain their GUI subsystem.

Independent Python SDK 2.3.0 acceptance used an actual disposable Windows broker
and endpoint over both transports, negotiating current 2026-07-28 and legacy
2025-11-25 MCP. Observed outcomes include persisted text write/native execution/
paged readback, create conflict preserving the file, binary upload/download, and
in-flight disconnect recovery with one original job and one invocation ledger.
The Go SDK also completed live HTTP discovery and persisted file readback. Controlled Go
regressions cover transport boundaries and machine-readable handles after a
failed broker poll. The Python HTTP client needed an explicit read timeout above
the adapter's eight-second wait; both timeout layers are documented. Generated
JSON/TOML snippets are parsed independently.

The work is stacked on PR #127. SDK interoperability does not establish an
OpenClaw/VS Code agent turn, installed fleet upgrade, Linux/Android lifecycle,
OAuth support or a public gateway. Runtime credentials and detailed evidence
remain outside Git; fixture processes are owned and stopped after the drill.

## 30 October 2026 — Files locations and folder history

Issue #125 follows diagnostics (#123) and responsiveness (#126). Files now has
account/service-home, root and standard Windows user-folder shortcuts, native-path
breadcrumbs and back/forward. History records successful folder listings only;
Back returns from a file preview or failed location to the last working folder.
Tab-local memory restores the last folder for the exact device/route/profile/account
without issuing a request. Identity changes clear the current result and do not
inherit another account's folder history. Navigation no longer produces repeated
job-ID toasts; detailed execution identity remains available.

A rebuilt companion and actual browser against a disposable native Windows
endpoint completed nested-folder navigation, UTF-8 readback, back/forward,
breadcrumb navigation, a missing-path failure and recovery, and reload without
automatic dispatch. Desktop and phone-width layouts were inspected. Development
capture was enabled on that preview; its exported report excluded fixture paths
and contents. Controlled regressions supplement the live path with identity
changes and POSIX/UNC roots. Installed services and other-platform acceptance
remain separate.

## 30 October 2026 — Responsive file jobs and visible progress

Issue #124 addresses an observed long command blocking unrelated file work and
queued work expiring before launch. An updated endpoint permits one read-only
file job alongside one ordered command/write job. Cancellation and updater idle
checks account for both. Expiry is reconciled even while the execution lane is busy.
Changing captured output is journaled at most once per second, within the existing
combined bound; accepted/start/finish timestamps distinguish waiting from execution.
The browser follows acknowledged file IDs promptly and ignores older observations.

A disposable native Windows broker/endpoint/browser completed a long command
with visible intermediate output, concurrent file navigation/read, an ordered
second command, observed cancellation and a single-invocation ledger. This is
isolated Windows acceptance, not an installed fleet rollout or other-platform
lifecycle proof. Focused native child/journal/expiry tests supplement it.

## 30 October 2026 — Private diagnostics and development mode

Issue #122 adds a controller Diagnostics view/report, bounded private records of
request failures and observed job changes, and timed development capture for
request durations and browser categories. A metadata allowlist excludes raw
payloads and private inventory fields. Storage status and sampling are visible.
Development mode resets on restart; prior observations remain available. See
[Diagnostics](DIAGNOSTICS.md) and the PR for browser/persistence/privacy evidence
and the installed-runtime boundary.

## 30 October 2026 — Folder navigation instead of directory reads

Related work: #18. A reported Windows directory-junction selection issued
`files.read` because the listing only reported `is_dir: false`. Live inspection
of that same path returned a directory; listing it separately returned the
operating system's access denial. A disposable native Windows junction reproduced
the ambiguous listing metadata. These are two distinct behaviors, not evidence
that the regular-file guard should be removed.

The Files navigation follow-up inspects ambiguous entries before choosing a
read or listing, explains unsupported types and permission failures, and keeps
the path action visible at narrow widths. It preserves the selected execution
route and cancels stale navigation intent when the selection changes. No broker,
endpoint permission, filesystem ACL or private deployment identifier is changed.
The associated PR records focused regression and actual browser evidence.

## 30 October 2026 — Application branding and signed automatic updates

Related work: #67 and #13. Added an editable small vine/USB mark with multiresolution
Windows icons, executable product/version resources, matching tray/favicon/Linux
launcher artwork, and Android expanded notification branding. Executables expose
their embedded Git revision and modified-source state; local/device status and
the tray show that provenance without reading credentials.

Added a separate endpoint supervisor with pinned signed feeds, exact artifact and
clean-source verification, an idle disconnect handshake, durable prior-binary
recovery, matching-PID reconnect checks and failed-candidate quarantine. Explicit
activation helpers preserve the existing execution identity. Focused regressions
cover trust failures, interrupted swaps and busy/uncertain drain refusal; the
isolated real-process update/rollback drill supplies the workflow acceptance path.
Native platform execution and installed rollout results belong in the PR evidence,
not an inferred fleet-wide claim. Old broker identity migration and Android
lifecycle constraints remain applicable.

## 30 October 2026 — Controller dashboard UX

Related work: #18, based on the PR #70 integration at `125240b`.

Replaced the oversized overview/card layout with a searchable device list and separate Job history, Files and Live activity workspaces. Commands now begin with a platform-aware script editor; literal arguments and execution settings remain explicit. Job results put output and exit status before diagnostic metadata. Files gain parent/home navigation, a separate text editor and clearer accepted-job feedback. Existing authentication, CSRF, unknown-outcome handling and broker contracts remain in place. Source assets were formatted for maintenance.

A first-pass GUI build completed actual Windows browser command/output, directory/read navigation, UTF-8 write and independent disk readback, durable history after reload, and cancellation reporting observed termination. Desktop and phone-width device/file views were inspected. Focused dashboard Go tests/vet and script lifecycle/route/path checks completed on the final source. The last polish changes need a rebuilt-browser pass: automatic approval review blocked that preview restart and the operator requested publication with the check pending. See [Dashboard](DASHBOARD.md#ux-verification-boundary--30-october-2026) for the tested artifact and limits. No installed upgrade, main merge or other-platform acceptance is implied.

## 29 October 2026 — Outstanding PR integration and executed drills

Related work: PR #70, PRs #113–118, and issues #7, #8, #9, #10, #12 and #14.

Preserved the outstanding PR commits and the stop-confirmed Android uninstall follow-up, then corrected their remaining observation and cleanup defects on the integration owner's branch. Offline/list/terminal checks now require valid structured evidence; inspector errors cannot mean absence. Crash cases require the actual accepted-before-launch and durable-before-ack boundaries. Restore and identity drills observe refusal of a new authority before an explicit switch and removal of the override. Transfer resumption permits a legitimate zero persisted cursor before the first flush and still requires byte-identical completion.

Windows uninstall matches the exact generated task/action/config/account contract, escapes WQL literals and confirms owned processes stopped before unregistering. A real disposable Task Scheduler drill removed the target while preserving a same-binary task using another configuration. Native Windows execution observed both parent and child termination and a stopped heartbeat. Android uninstall now contains both endpoint and native companion selection, refuses missing/erroring inspectors and preserves data when either process cannot be confirmed stopped; native Linux fixtures exercised those failure paths.

Native Ubuntu drills completed restore/reconciliation, crash replay, security, file/CAS bytes, interrupted transfer resume, cancellation, terminal sessions, MCP/dashboard API and signed update/rollback paths. Native Windows Go/vet/browser-script checks, packaging, execution and signed-release checks completed. A deliberately raised memory quota failed the corrected admission-boundary regression. These observations are scoped to disposable runtimes, not installed-service or reboot acceptance.

The Android tray built for amd64 and arm64, and the amd64 entry point ran in the emulator. Termux notification recovery on the new build remains unverified after local execution policy blocked its setup step. Hosted Actions also did not start because of the account payment/spending restriction. The [integration review](INTEGRATION_REVIEW_2026-10-29.md) records exact source heads, evidence provenance and remaining gates. No main merge, release, physical-device work or installed-service upgrade occurred.

## 29 October 2026 — Presence and restore integration corrections

Related work: PR #70, #7, #14 and #67.

Integrated main through `8a9ff73` while preserving the native tray, quiet Windows packaging, credential-generation fencing and both ConPTY cleanup regressions. CLI and native launch now share one ownership handshake: missing proof, redirects and foreign destinations fail closed. Windows browser opening uses the shell API without a console child. The optional health listener shares the endpoint's actual connection state and omits a registration timestamp until one has been observed. Alternate presence installers are retired in favour of `tendril-tray`.

Android notification publication retries transient provider failures with bounded backoff and cancellation; local provider-failure checks establish retry behavior, not unattended device startup. Restored journal adoption now has separate count/byte limits and quarantines nonterminal observations. A never-issued same-request placeholder is replaced atomically by the original job, with a durable lookup alias; possibly issued conflicts require operator reconciliation. Recovered history cannot dispatch work. Focused SQLite/API checks observed alias/result persistence across broker reopen, later completion, refusal of ambiguous collisions, and the reserved recovery capacity boundary. The full native Windows Go suite completed, including actual ConPTY process/handle checks. These are source and isolated verification results, not an installed broker upgrade or sign-in/reboot acceptance.

## 29 October 2026 — Actual Android execution and lifecycle acceptance

Related work: #5, #11, #12, #67, PR #70.

Ran the requested Termux execution cases on the installed Android emulator through the actual MCP/CLI route, including independent persisted-byte/hash verification and an observed stopped child heartbeat after timeout. Screen-off execution, bounded forced deep idle and original-job recovery across an emulator transport interruption worked. Actual notification action opened the protected localhost page. The [acceptance record](ANDROID_ACCEPTANCE_2026-10-29.md) pins exact pilot artifact hashes and their modified-build provenance instead of attributing results to untested current-main binaries.

A real reboot exposed a startup gap: the endpoint appeared only after opening Termux during the observation, and the native companion exited on its initial notification error. Force-stop required explicit relaunch after reopening Termux. Both processes were restored; enrollment configuration/certificate, binaries, retained job identity and test data were verified intact, as were the private dashboard boundary and restored idle/transport settings. The broad process match in the Termux uninstaller prevented an appropriately contained live uninstall test. No source implementation, broker installation or physical phone was changed; lifecycle acceptance remains open.

## 29 October 2026 — Shared agent coordination and review refresh

Related work: PR #70, upstream changes through #101, and the open acceptance issues indexed in [Backlog](BACKLOG.md).

Added a shared coordination note for the other contributor and Codex with proposed branch/file ownership, a PR-discussion claim protocol, source-linked review findings and explicit release gates. The refresh distinguishes real upstream progress (ConPTY handle lifetime, Unix database permissions, restored-journal adoption, portable temporary-directory templates and Ubuntu subprocess/protocol CI) from unresolved process/scratch containment, launcher, alternate presence, Windows uninstall and recovery-contract problems. The current integration rehearsal has nine conflicting files; the Windows session lifecycle requires semantic reconciliation, not a mechanical union.

This is a documentation/coordination change. No merge, deployment, service restart or acceptance-issue closure was performed. Work assignments remain proposals until the receiving agent claims them, and the note does not widen deployment or network authorization.

## 28 October 2026 — Android uninstall selector repaired to own exactly its installation

Related issues: #12 (native installation/uninstall), and the source finding in the Android acceptance record (`ANDROID_ACCEPTANCE_2026-10-29.md` at `24943be`): *"`pkill -f 'tendril-endpoint -config'` can select the actual same-UID endpoint across directories. An owned-process fix is needed before genuine uninstall/state-retention acceptance."*

`scripts/android/uninstall-termux.sh` stopped using that broad pattern: it now matches the launcher's exact absolute command line - this installation's binary path plus its own state config path, regex-escaped - so a second Termux installation (another profile or scratch tree, same UID) is never touched. This is the N1 lab-drill containment principle applied to the production uninstall path.

`scripts/lab/termux-uninstall-selector-drill.sh` (thirteenth CI drill) rehearses the script against two synthetic installations: the targeted endpoint stops, the sibling installation's endpoint **survives** (running the pre-fix script through the drill fails exactly here: `UNOWNED PROCESS KILLED`), binaries/boot entry are removed while state is retained by default, and `--remove-state` is the only state-ending path. This is script-logic rehearsal on the runner, **not** the live emulator uninstall acceptance, which stays open until it is re-run against a clean integrated artifact.

## 28 October 2026 — File adapter and transfer contracts now have a live-endpoint drill

Related issues: #5 (native execution and file adapters), #9 (conflict-aware edits and resumable transfers).

The file adapter and chunked transfers had unit tests and MCP tool listings but **no live-endpoint rehearsal** in CI - byte fidelity and the compare-and-swap guarantees were only asserted at the Go layer. `scripts/lab/files-transfer-drill.sh` (now in the CI lane, twelfth bash drill) pins the observable contract against a live synthetic endpoint:

- **Bytes stay bytes.** A blob containing NUL and CR/LF plus random bytes round-trips write→read and upload→download with matching SHA256 at every hop - the raw-bytes encoding is verified, not assumed (the standing rule against forcing UTF-8 for arbitrary programs).
- **Compare-and-swap both directions.** A replace carrying the *true* current hash rewrites; a wrong hash fails with exactly `FILE_CONFLICT: content changed`; replacing a vanished file refuses with `FILE_CONFLICT: expected content absent` and does **not** create the file. Uploads enforce the same precondition.
- **Rejection classes are the contract.** Malformed/misplaced `expected_sha256` and unknown write modes are refused at **protocol validation** (submit-time 400 with the exact token), while endpoint-side conflicts arrive as **failed jobs** with preserved errors - and create-over-existing stays the **native OS error** (`... : file exists`), not a tidied-up conflict token. The endpoint's `UNSUPPORTED_WRITE_MODE` default turned out to be defense-in-depth the public API never reaches; the drill states that instead of pretending to exercise it.

A same-day operator review of the merged drill requested two assertion tightenings, both negative-controlled: the C2 lead must **actually succeed** (an `outcome_unknown` lead would let a cancellation regression that disturbs unrelated work pass as "unaffected") - forcing an endpoint restart mid-window now fails the drill; and the recorded-PID check now **pre-observes the PID running before cancellation** through the exact `probe_pid` helper that later classifies death, so a broken inspector (missing binary, stderr output) fails loudly as `inspector:*` instead of an empty `ps` silently counting as "gone". Evidence wording stays scoped to the recorded child plus the broker result; managed-parent/group-wide observation is still not claimed.

Two evidence bugs surfaced while writing it (caught before merge, both in the drill, not the product): the request helper passed shifted arguments, and content used a `content_b64` field the protocol never defines (`content` carries base64 directly). A negative control - feeding the *wrong* hash into the compare-and-swap **success** path - makes the drill die exactly as it should.

## 28 October 2026 — Cancellation contract drill: the request→observed-termination rule now has CI coverage

Related issues: #8 (cancellation, quotas and offline queue rules), with the standing product rule "cancellation is a request until termination is observed."

The cancellation path had unit tests and a live pilot history but **no lab drill** — the observable contract between "operator asked to stop" and "the OS process is actually gone" was unguarded by CI. `scripts/lab/cancellation-drill.sh` pins three windows against a live synthetic endpoint (it joins the CI `lab-drills` loop, now eleven bash drills):

- **C1 cancel mid-run.** The command backgrounds its own `sleep` so the *grandchild* pid is recorded; on cancellation the drill independently confirms that pid stops existing (polling, and treating a zombie as dead — a SIGKILLed process can linger unreaped for a beat), that the command's completion marker stays absent (it never ran to the end), that the terminal job reports **observed stopped** rather than *unconfirmed*, and that the request was invoked exactly once (cancellation must not rerun). POSIX termination here is a SIGKILL to the whole process group — no graceful-signal grace is promised on this platform (Windows uses job objects); that is stated in the drill and now verified independently, not inferred from the state label.
- **C2 cancel before launch.** A queued sibling cancelled while a lead job runs must close `cancelled` with **zero** invocations and zero side effects — a provable no-op, distinct from the never-rerun rule for work that had started.
- **C3 cancel at the API boundary.** Cancelling a terminal job is an **idempotent 200** (state unchanged), not an error — inventing a 409 would be its own untruthful gate. Cancelling an unknown id is a refusal.

Two fixes fell out of writing the honest assertions rather than accepting whatever the code returned:
- The cancel handler leaked the raw storage-driver error (`sql: no rows in result set`) for an unknown job id, while the GET path already mapped it to `job not found`. The cancel path now maps the same way, and a new unit test (`TestCancelUnknownJobReturnsMapped404`) pins both the mapped refusal and the "no raw driver error" property.
- The drill's own `sleep 30 & echo $!` marker was initially captured in the **drill** shell (getting the endpoint's pid) instead of the endpoint shell — the grandchild-survival check was watching the wrong process and reporting a false failure. Escaping `$!` so it expands on the endpoint side fixed a real bug in the *evidence*, not the product. This is the same heredoc/quoting trap class the earlier drills documented.

## 28 October 2026 — The signed-update chain moved from dev-host rehearsal into CI (coordination release gate)

Related work: #13 (UPDATE-01) and the coordination note's release gate "exercise signed update rejection/rollback against the integrated build."

The three signed-update drills (`update-release-chain-drill.sh`, `update-live-swap-drill.sh`, `update-rollback-drill.sh`) had stayed dev-host-only for two reasons that the N1/N2 work had already half-closed: they hashed artifacts with macOS `shasum` (absent from runners - now `lab_sha256`, python hashlib, in the shared library) and their HTTP release servers used a fixed port 8099 with unowned PIDs (now free ports and recorded PIDs via `lab_start`). They are appended to the CI `lab-drills` loop, so every push now walks the full rejection chain (untrusted key, tampered envelope, expiry under the real clock, downgrade, staged-bytes mismatch, wrong expect-version) and both live rehearsals: the hash-correct-but-broken candidate refused by the version probe before any move, and the apply-go-bad-recover cycle where a probe-passing candidate goes live, dies on start, shows an honestly offline device view, and is recovered to the prior version from the retained backup with the same device id and an untouched spawn ledger. This directly arms the note's remaining release gate ("exercise signed update rejection/rollback... with preserved enrollment and no duplicate execution") with per-push evidence on the integrated build instead of dev-host memory.

## 28 October 2026 — N2: lab drill gates assert truthfully, and two broken harness behaviors die on the spot

Related work: finding N2 of the [coordination note](AGENT_COORDINATION.md) on #70, claimed with N1 and delivered here.

The bash release-chain drill previously *printed* every rejection (`... 2>&1 | head -1`) and asserted nothing: a gate that accepted a broken artifact, or a rejection that lost its machine token, still exited 0. Every rejection now demands the exact token (`UPDATE_UNTRUSTED`, `UPDATE_EXPIRED`, `UPDATE_DOWNGRADE`, `UPDATE_CANDIDATE_MISMATCH`, `refusing to install`) plus a non-zero exit, and the good path's payload fields are checked; two negative controls confirm the assertions bite - remove the staged-bytes tamper and the drill dies with "the gate accepted a broken artifact". The crash-boundary drill previously recorded contract breaks "as-is" and retried the window, which let a duplicate execution or a lost retained output hide inside "partial coverage (re-run)"; a duplicate invocation, a rerun of an accepted-never-spawned job, side effects from a never-spawned job, or a succeeded terminal without its retained output are now fatal (`DRILL-FAIL (invariant, not timing)`), while "the runner beat us to the crash" stays an explicitly labelled retryable timing miss - the mutation harness (force the invocation count to 2) dies immediately on the duplicate-execution invariant, and unmutated runs are stable at full A/B/C coverage. The security drill's anonymous-API check accepted *any* exception as a rejection, so a downed endpoint passed; it now requires an authenticated control call to return 200 first and then exactly HTTP 401 - a transport error fails as vacuous. The PowerShell drill's Windows timeout row used `cmd /c timeout`, which errors out instantly when stdin is redirected and never reaches the deadline; it now uses noninteractive `ping`, with a completion marker that must be absent after `timed_out` so the drill observes the termination instead of trusting the state label (the corrected Windows row stays Windows-only acceptance; the runner keeps the PosixSmoke lane). Honest scope note: on POSIX a compound `sleep 30; echo ...` changed how the deadline kill classifies the direct child (`failed` with empty termination instead of `timed_out`) - caught by local run, POSIX branch kept as the single-command workload that matches the proven bash path.

## 28 October 2026 — N1: lab drills now own exactly what they start (coordination note)

Related work: the [coordination note](AGENT_COORDINATION.md) posted on #70 - finding N1 (contain lab processes and scratch) is claimed and delivered here.

Every bash drill now sources `scripts/lab/lab-common.sh`: the cleanup contract is *ownership*, not pattern matching - only PIDs recorded by this run are signalled, so `pkill -f 'bin/tendril-...'` (which fixed Linux's 15-char comm truncation but still reached across checkouts and installed services) is gone entirely. Scratch allocation is fail-closed end to end (the old `$(cd "$(mktemp ...)" && pwd -P)` masked a failed mktemp when `cd ""` "succeeded" and mkdir later created directories in the wrong place), scratch inside the checkout is rejected, listener addresses come from `TENDRIL_DRILL_IP` or the host's own private interface instead of the dev-machine address baked into shared tooling, and ports default to OS-allocated free ones - so even a drill killed with SIGKILL cannot collide with its next run. `update-release-chain-drill.ps1` stopped deleting arbitrary caller-supplied `-Scratch` trees: it creates an exclusively owned `lab-run-<guid>` child (refusing if it already exists) and removes only that, re-checking the leaf name at cleanup. Ownership also exposed latent ordering assumptions the pattern-kills had been papering over: the crash-boundary drill now kills the tracked previous instance before every restart and waits for re-registration before submitting (submitting into the offline window previously "passed" against a displaced process), and role logs append rather than truncate so multi-generation restarts stay inspectable. The contract is pinned by a runnable selftest (`lab-hygiene-selftest.sh`, now the first stage of the CI lab-drills lane): sentinel processes deliberately matching the historical kill patterns plus a pre-existing drill-shaped file must survive a successful run AND a forced-failure run, while the run's own children must be gone after both. Documented rather than automated: processes orphaned by SIGKILLing the drill itself linger until the operator stops them - half-hearted cross-run cleanup was the old sin, not a new one.

## 28 October 2026 — Gated-but-dead update candidate drilled; swap core can no longer clobber its own backup (#13)

Related work: #13 — UPDATE-01's recovery half ("a signed broken candidate recovers to a working prior version without relying on the candidate process") had a guard test for the post-swap probe but no live rehearsal of the full apply-go-bad-recover cycle, and the backup slot itself had never been adversarially inspected.

`update-rollback-drill.sh` closes both. The candidate is deliberately the worst case: it passes signature, hash and the `-version` probe, then exits immediately when actually started - gates cannot see run-time death, which is exactly why recovery must not depend on the candidate. The device view is checked for an honest offline state (no registration, no stale-online), then recovery restores the prior version through the same swap primitives and the retained backup: same device id re-registers, original announced version back in the broker view, job history and spawn ledger unchanged. Constructing that recovery step exposed a genuine trap: a swap whose `-staged` argument is the swap's own backup path (`<binary>.tendril-backup`) set the first rename to overwrite the very file being installed, leaving the target missing and the retained backup destroyed - a self-inflicted second failure *inside the recovery path*. `Swap` now refuses staged==backup (and staged==binary) before any rename with an operator-actionable message, pinned by `TestSwapRefusesBackupSlotCollision`, and the drill does the correct operator move: copy the retained backup to a fresh name, swap that. Service-level restart-and-watch automation on real tasks/units/Termux remains the pilot acceptance act.

## 28 October 2026 — Live signed update swap against a running enrolled endpoint (#13)

Related work: #13 — the signed-release chain drill had proven sign/verify/fetch/swap over throwaway binaries, but nothing had exercised the swap where it actually matters: an endpoint enrolled and streaming under a live broker.

`update-live-swap-drill.sh` closes that gap and asserts the whole arc verbatim: the broker's device view reports the endpoint's announced version (`0.1.0-dev`); a signed 9.9.9-live candidate passes the gates and `update swap` replaces the RUNNING binary path in place, keeping a prior-version backup; after a process restart the same device id re-registers and the device view announces `9.9.9-live`; the pre-update job reads back `succeeded` with its spawn ledger still at one invocation - an update never re-executes anything. The subtle case is the centerpiece: a candidate that is hash-CORRECT but broken (executes, cannot report a version) must be refused by the probe BEFORE anything moves - drill proves the live binary untouched, the running endpoint never stopped, online throughout. That refusal also surfaced a stuttering user-facing error (`staged candidate candidate probe failed`), fixed to `refusing to install: candidate probe failed: ...` in the same PR. Limits stay honest per the script's own tail: service stop/start ordering, reconnection watching by the scoped helpers, and Termux scheduling remain pilot-host acceptance acts.

## 28 October 2026 — Every portable lab drill is now a standing CI gate (#7, #14, #6, #5, #4, #18)

Related work: #7, #14, #6, #5, #4, #18 — the rehearsal scripts written across these issues now run on every push and PR, not just in dev-host sweeps.

The CI `lab-drills` job grew from three drills to seven: execution-semantics, security-boundaries, dashboard-api, restore-fencing, mcp-stdio, identity-lifecycle and job-crash-boundary - the complete set that needs nothing but the runner itself. Two assumptions died in the process: the identity drill had been kept out of CI for "multi-hour staging" when it actually finishes in sixteen seconds (only cert expiry is unfalsifiable, and the drill says so), and the crash drill's SIGKILL windows turned out to cost 26 seconds - its up-to-three window re-drives make it CI-tolerant by construction while honest classification keeps any genuinely missed window a visible coverage failure rather than a false pass. Total job time: ~90 seconds, cheaper than one Windows job. That lane has since landed too: the runner ships pwsh, so the PowerShell drill's `-PosixSmoke` choreography now runs on every push as well - all seven cases green through the real `tendril-mcp`-era protocol from the PowerShell side on Ubuntu. One runner-only wrinkle surfaced: the script's non-Windows fallback listen address (a dev-host convention) does not exist on runners, so CI passes the runner's own address explicitly via `-ListenIP`. What stays genuinely offline by nature is now just release-chain (installed signing behavior) and the Windows-native rows the smoke deliberately cannot fake - cmd quoting, icacls denial text and code-page shapes remain a Windows-endpoint acceptance act. The real point for reviewers: any future change to broker restart, recovery, identity, boundaries, MCP or the dashboard now trips a live end-to-end rehearsal on Ubuntu CI minutes after the push, and the drills themselves cannot bit-rot unnoticed.

## 28 October 2026 — What the runner taught about the drills themselves (#14)

Related work: #14 — adding `restore-fencing-drill.sh` to the CI `lab-drills` job turned into the most instructive failure series so far, and the lessons are about the harness, not the product.

Three runner-vs-dev-host incompatibilities surfaced in order, each invisible on macOS: GNU `mktemp -t` needs explicit X-templates; GNU `stat -f` stats the *filesystem* while the permission checks wanted `-c`; and the deep one - **Linux truncates process `comm` to 15 characters**, so `pkill -x tendril-endpoint` (16 chars) matched *nothing* on runners, letting earlier drills leak live endpoints into later ones while the fencing drill's own restart hit its single-runner lock. Worse, several fencing assertions were **vacuously satisfied** by the dead peer: "R2 reports offline" passed because a failed CLI call isn't `"True"`, and "submit through the stale copy is refused" passed because a connection error exits nonzero. The drill now gates on *reachable-and-honest* rather than *not-True*: readiness loops fail explicitly, offline views require a successful parse returning False, and the failover debug dump prints process listings, logs and the endpoint's own broker field. All drills switched to path-anchored `pkill -f 'bin/tendril-...'`, which is also safer on a dev host - it can never match an installed service binary outside the repo's own bin. After the fixes the four-drill CI job is green twice at ~46 seconds, and the strict-gate discipline is the real output: an assertion that passes when the thing it inspects is gone is not evidence.

## 28 October 2026 — CI lab-drills job: three live drills become standing regression checks (#5, #4, #18)

Related work: the drills written for #5, #4 and #18 had lived only in dev-host sweeps; nothing stopped the product - or the drills themselves - from silently rotting between sweeps.

The CI workflow gains a `lab-drills` job on Ubuntu that builds the binaries and runs the three drills that need no special hardware: execution-semantics, security-boundaries and the dashboard API rehearsal. To make them runner-portable the drills accept `TENDRIL_DRILL_CIDR` (the job derives the CIDR from eth0's actual prefix length - a hardcoded `/24` derivation would have failed on a differently masked runner network); the dev-host defaults are unchanged. The job proved its worth within ten minutes of existing: its first two runner runs caught a GNU-vs-BSD `mktemp` template incompatibility and a `stat -f` permission-check bug (GNU `-f` stats the *filesystem*, not the file) that every dev-host run had been hiding behind macOS behavior - precisely the portability rot that Ubuntu CI exists to catch. The longer and more timing-sensitive rehearsals (crash-boundary's SIGKILL windows, identity staging, MCP stdio sequencing, restore fencing) deliberately stay out of CI cost for now; their value is unchanged on the dev sweep, and the CI trio keeps the always-on floor cheap while catching exactly the class of regression the restore/journal adoption fix demonstrated: end-to-end protocol behavior unit tests can't see.

## 28 October 2026 — Dashboard API drill: #18's boundary claims made repeatable (#18)

Related work: #18 — its localhost/Host/CSRF/one-use-ticket/no-secret claims had browser evidence but nothing that could be re-run when the dashboard or proxy surface changes.

`scripts/lab/dashboard-api-drill.sh` now drives the real embedded-assets dashboard over plain loopback HTTP: lsof proves the loopback-only bind; a foreign `Host` is refused 403 before any authentication (boundary first, credentials second); anonymous API 401; the launcher key is asserted 0600; Bearer launch returns a one-use `#connect=` code whose second redemption 401s; state-changing calls without `X-Tendril-CSRF` 403; a complete `protocol.Request` submit through the proxy reaches `succeeded` with decodable output; the jobs list is byte-identical across reloads — broker-backed history, not browser memory; CSP/X-Frame-Options present; and neither operator token nor launcher key bytes appear in any API body. Authoring notes worth keeping: `/api/launch` must arrive WITHOUT an `Origin` — the no-browser-context rule is precisely what stops a web page riding the launcher path — while browser-ish POSTs require one; and the proxy takes the raw protocol request, so a "command submission" is the full validated `Request`, mismatches surfaced as `PROTOCOL_MISMATCH` rather than guessed defaults.

## 28 October 2026 — Duplicate-restored-brokers drilled; journal newer than snapshot no longer wedges restore (#14)

Related work: #14 — "prevent two restored brokers commanding the same endpoints" had never been exercised with two live restored copies, and the journal-vs-older-snapshot interaction was untouched territory.

`restore-fencing-drill.sh` restores one snapshot into two fresh state directories and runs both brokers at once: same CA, same broker id, one endpoint between them. The one-commander invariant holds mechanically - the stale copy reports the device offline and refuses submits with 409 `DEVICE_OFFLINE` (a stale broker cannot even queue work), the live copy executes with exactly one invocation, both copies retain the pre-snapshot job as `succeeded`, and failover moves the stream cleanly with the abandoned copy flipping offline. But the failover exposed a real defect: the endpoint's journal legitimately knows jobs created after the snapshot moment, and `record()` answered those replays with `unknown job`, killing the stream — so **an endpoint could never attach to a restored-from-older-backup broker at all**, reconnecting forever. The broker now adopts such records when they are self-authenticating against that authenticated stream (device/route match, internally consistent request digest, output limits) and acks them: history across a restore survives, replays still never re-execute, foreign-device and tampered-digest records stay refused (`TestRecordAdoptsUnknownJobAfterRestore`), and the drill verifies the whole sequence live — rehearsal catching what pure unit tests around backup/restore had missed.

## 28 October 2026 — PowerShell-side execution-semantics drill for the Windows EXEC row (#5)

Related work: #5 — the bash drill covers every POSIX row; the Windows row needed the same choreography written for Windows primitives, not translated afterwards under pilot pressure.

`scripts/lab/execution-semantics-drill.ps1` carries all seven cases through `powershell.exe`/`cmd.exe`, icacls deny-ACE permission denial, RFC1918 listener auto-detect and job-object termination, with a `-PosixSmoke` mode so the PowerShell choreography (submit/wait/paginate/assert, JSON-without-BOM request files, Start-Process lab) can be proven on any dev host before a Windows box is asked to trust it. The smoke is green end-to-end here, including the Unicode/metacharacter literal arriving as its **own argv element** through the OS quoting layer into a `-File` helper's parameter binder — a shape chosen only after discovering that `powershell -Command` concatenates trailing arguments into script text, which would have silently dodged the exact quoting hazard the Windows row exists to test. Also encoded: lab cleanup filters processes by the repo's own `bin` path so a pilot host's running service endpoint is never touched, and scratch dirs resolve through ancestor symlinks via `getcwd` because broker init refuses state paths crossing links. The Windows-only rows (cmd quoting maze, code-page byte shapes, ACL denial text) remain explicitly unexercised until they are exercised on a Windows endpoint — the script's own summary states that rather than hiding it.

## 28 October 2026 — Security-boundaries drill + broker database files tightened (#4)

Related work: #4 — the remaining gate names the "full wrong-target/capability and synthetic secret-marker matrix", and storage permissions were a "record", not a rehearsal.

`scripts/lab/security-boundaries-drill.sh` now runs that matrix against a dev-host broker with two synthetic endpoints (full-scope and exec-only): lsof-verified listener scope (API loopback-only, device listener private, no wildcard), 401 for anonymous API calls, and a notable consistency observation — unknown device, ungranted capability and ungranted profile are all refused with the identical 403 `PERMISSION_DENIED`, so the broker leaks no device existence at the submit surface. A third endpoint pointed at a CLAIMED ticket fails `enrollment already used`, and the on-disk section asserts rather than admires: 0700 state dir, 0600 keys/tokens/configs, consumed token files deleted after enrollment.

That last section exposed a real gap the drill turned into a fix: SQLite creates `host.db` and its WAL sidecars at 0644 — readable by any process running as the broker user, meaning job output had OS-user isolation but not file-level isolation. The broker now chmods its own database files to 0600 at startup (covered by `TestPrivateProtectSQLiteFiles`), which also self-heals existing installations on their next broker start; the drill then verifies the tightened modes live, closing the loop between rehearsal and hardening.

## 28 October 2026 — MCP stdio drill: LOOP-01's protocol half, with no LLM in the loop (#6)

Related work: #6 — LOOP-01's remaining detail is native Codex captures per platform, but its "job handles, correct state, bounded output cursors" half had no automated check at all; the agent transport was only ever evidenced by an agent using it.

`scripts/lab/mcp-stdio-drill.sh` now drives `tendril-mcp` with raw JSON-RPC over the real stdio transport: handshake negotiation, the full 12-tool surface, device-scoped `exec` returning durable job handles (identity/route/profile attached), exactly-4096-byte output windows with `next_offset` cursors (verified against a marker-pattern program, where different offsets really do return different windows), Unicode file round-trip, and `mode=create` over an existing path surfacing as a **durable failed job** carrying "file exists" instead of a transport-level error. The check with the most LOOP-01 weight: a second, separate `tendril-mcp` process re-fetches and paginates the job the first process started — durable status outliving the calling session, mechanically. Three authoring traps the script now documents so nobody re-learns them: the stdio server exits when stdin closes (responses must be awaited, not fired-and-closed), file paths through the tools must be absolute, and tool failures arrive as job states, never JSON-RPC error frames.

## 28 October 2026 — ConPTY teardown hang fixed: no handle release while a read is in flight (#10)

Related work: #10 — a `native (windows-latest)` CI job hung for 10 minutes in `TestConPtyCloseTakesProcessTree`; the identical workflow passed at the same commit, so it was timing-dependent and easy to dismiss as noise. The panic dump said otherwise.

Reading the goroutine dump: the test goroutine was parked inside `CloseHandle(outRead)` in `Cleanup`, while an abandoned inner goroutine of `ReadOutput` sat in a synchronous `ReadFile` on that very handle. On Windows, closing a handle with pending I/O blocks the *close itself* until the I/O completes — and for a ConPTY output pipe the read only ends when every write end closes; with the shell already dead and the endpoint's own copy of the write end still open, nothing ever completed. `ReadOutput`'s process-exit race (which returns EOF two seconds after exit while the inner read may still be pending) makes that state reachable on any close that beats the banner read by milliseconds. Fix: reorder teardown the way the ConPTY API intends — job handle, `ClosePseudoConsole` (shuts the conhost side), the endpoint's write ends, **then** wait for every registered in-flight `ReadFile` to actually return before releasing the read handle; each read registers and deregisters around its syscall. A 12-iteration regression test closes a fresh `cmd.exe` session while its first output read is in flight and fails at a 15-second deadline instead of hanging CI if the race returns. Verified: `go vet` clean for both platforms; unix suites unchanged locally; the Windows CI runs on this branch are the live confirmation.

## 28 October 2026 — Execution-semantics drill: the POSIX row of the EXEC matrix, repeatable (#5)

Related work: #5 — its remaining gate names the "equivalent all-platform script/encoding matrix and explicit unavailable-interpreter/permission-denial cases", and nothing in the repo could re-check those rows on demand.

`scripts/lab/execution-semantics-drill.sh` now asserts them verbatim against the implemented contract, all seven cases green on the dev host: Unicode + shell-metacharacter literals carried through **argv** (not shell strings) into a file whose sha256 matches *both* the bytes streamed back and the endpoint's disk; `exit 7` surfacing as `failed` with `exit_code: 7` and verbatim stderr; `/no/such/interpreter` and chmod-000 reads returning the OS's own errors (`fork/exec ... no such file or directory`, `Permission denied`) unvarnished; `0xff 0xfe ... 0x00` round-tripping byte-exact with `encoding: raw-bytes`; 600 KiB of stdout truncated at exactly 262144 with `truncated: true`; a 1.5 s deadline on a 30 s sleep closing `timed_out` with the termination line — including its own honesty about scope ("descendants that create another session/group are outside scope"). The script stands up its own disposable lab and runs unchanged on any POSIX endpoint (Ubuntu, Termux); the Windows row is the same shape through the Windows endpoint. One drill-authoring trap worth recording: `sh -c` positional indexing starts at `$0`, and the request JSON's octal escapes must survive both the heredoc and JSON layers — each silent-corruption point got caught by asserting exact bytes rather than eyeballing output.

## 28 October 2026 — Identity-lifecycle drill: restore, revocation, re-enrollment rehearsed live (#14)

Related work: #14 — backup/restore and revocation/re-enrollment had verbs and code paths but no repeatable rehearsal; the acceptance lines ("what revocation stops immediately", "restore without duplicate execution") wanted observed outcomes, not reading.

`scripts/lab/identity-lifecycle-drill.sh` now walks it all on the dev host, green end-to-end: mid-job snapshot → restore into a fresh state dir → the **same device id** reconnects, and the in-flight job shows **exactly one invocation** across the restore; revoke-while-connected closed the live stream within half a second, refused the revoked endpoint's reconnection despite a valid certificate, and reconciled its in-flight job to `outcome_unknown` rather than losing it; explicit re-enrollment under the same logical id brought the identity back to work. Three operational facts surfaced from actually running it — each now documented in OPERATIONS and the drill header: enrollment *consumes* its token (endpoint deletes the token file and drops the `token_file` reference from its config), a stale `enrollment.csr` survives and must be cleared alongside cert/key, and the broker's Ed25519 leaf can't be probed with macOS curl (handshake fails on signature algorithms) — readiness probes must use the Go CLI. Certificate **expiry** remains honestly code-level: leaf validity is fixed at three months with a 30-day renewal window and renewal needs a live authenticated stream, so no lab-scale knob exists; the drill prints that limitation rather than hiding it.

## 28 October 2026 — Job crash-boundary drill: all three JOB-03 windows, repeatable (#7)

Related work: #7 — its own progress note warns that one observed crash window must not be equated with the matrix, and nothing in `scripts/lab` could re-exercise the windows.

`job-crash-boundary-drill.sh` now does, with the command's own **spawn ledger** as the invocation oracle: window A wedges a queued job behind an in-flight one so "accepted, never spawned" holds by construction; B crashes mid-run; C crashes after exit, before acknowledgement. All three observed in one deterministic run (exit 0), and the drill corrected *my* expectation on the way: the accepted-but-unspawned job does **not** auto-resume after restart — the endpoint fails it closed with `RESTART_BEFORE_LAUNCH: execution was not started` at zero invocations, which is the safer contract (never-executed is provable; the caller retries deliberately under a new id). Mid-run crash closes `outcome_unknown` with the spawn ledger frozen at one despite the orphaned child still finishing — OS reality, not re-execution. After-exit crash replays the terminal as `succeeded` with retained output. Getting there required honest lab fixes along the way (the broker assigns its own job ids; offline submits are rejected `DEVICE_OFFLINE`; **stranded displaced endpoint processes silently stole later windows until the drill killed all instances** — exactly the kind of fake-green this repo warns about). Broker-restart windows remain the separate, already-drilled half; the pilot-host run of this script is what would widen the JOB-03 evidence line.

## 28 October 2026 — PowerShell release-chain drill for the Windows side of UPDATE-01 (#13)

Related work: #13 — the signed-release chain drill was bash-only, leaving the Windows pilot hosts without a rehearsal path for the same UPDATE-01 gates.

`scripts/lab/update-release-chain-drill.ps1` now carries the identical gate sequence in portable PowerShell: same build/sign/serve/reject/swap choreography, but the artifact server is an in-script `HttpListener` background job — pilot Windows boxes need no Python. Two portability decisions came from actually **running it end-to-end here (12/12 checks, exit 0, scratch self-removed)** with a standalone PowerShell 7.4: manifest JSON is hand-built because `ConvertTo-Json` collapses single-element arrays differently across PowerShell 5.1 and 7+, and file appending uses `FileStream` because `File.AppendAllBytes` doesn't exist in the .NET PowerShell 7.4 ships with. A PowerShell-parse pass covers the script, and non-admin Windows runs get an actionable `netsh http urlacl` hint when the listener can't bind. Running *it* on the actual Windows hosts remains the UPDATE-01 acceptance act; this removes every excuse except the host itself.

## 28 October 2026 — Uninstallers verify task ownership before acting (#12 gaps found in review)

Related work: #12 — reviewing PR #70, the owner found two gaps in the per-user uninstall helpers: the user-endpoint uninstaller unregistered its task without stopping or waiting for the running companion (the route could stay live after "removed"), and both it and the ADB-bridge uninstaller identified tasks **by name alone**, so a same-named task under another account, folder or action would be stopped and deleted blindly.

Both fixed with one shared guard (`scripts/lab/windows-task-ownership.ps1`): a task is touched only when it sits in the **root task folder**, is bound to the **requested account** (SID comparison, with friendly-name principals resolved), and has an action running **this runtime's script** in the direct or recognized legacy form; anything else is refused without modification. After stopping, the uninstaller **waits for processes whose images live under the runtime to exit** before unregistering or removing state — a stuck companion now reports `TASK_RUNNING` and leaves the task installed rather than falsely reporting removal. The ADB helper's optional `-RemoveState` runs strictly after that wait.

Evidence, honestly tiered: PowerShell parsed all touched scripts with a real parser (a standalone pwsh was fetched into /tmp for the purpose — nothing installed system-wide), and `scripts/lab/task-ownership-test.ps1` runs the guard **object-level**: 9 cases on the dev host behaved as specified (direct/legacy accepted; foreign account, non-root folder, foreign executable, out-of-runtime script, missing `-File`, and unresolvable principal refused). The friendly-name-resolution case is Windows-only and skipped elsewhere; **live Task Scheduler behavior — stopping a running companion, the wait, and the refusal drill — still needs the Windows hosts**, which is exactly the acceptance line the finding set.

## 28 October 2026 — Full signed-release chain drilled live (#13, UPDATE-01 rehearsal)

Related work: #13 — UPDATE-01 ("rejects tampered/untrusted/disallowed releases") had unit coverage but never a single live chain on real built artifacts.

`scripts/lab/update-release-chain-drill.sh` now walks the complete contract on a dev host: build a candidate stamped with a newer release identity (`-ldflags -X ...BuildVersion=0.2.0`), keygen, sign a manifest, serve it over local HTTP, then hit every gate in order — **untrusted key** (`UPDATE_UNTRUSTED`), **manifest tampered after signing** (`UPDATE_UNTRUSTED` — the signature covers the manifest, so bumping the version inside breaks it), **expired manifest** (`UPDATE_EXPIRED`, fired at verify against the real clock with valid artifact fields — an earlier attempt let manifest-contract validation trip first on fake hashes, which would have overstated what was tested), **disallowed downgrade** (`UPDATE_DOWNGRADE`), **tampered staged bytes** (`UPDATE_CANDIDATE_MISMATCH` at the hash gate) — then a clean fetch, `verify-binary`, and `update swap` ending `applied_version: 0.2.0` with the backup kept, plus an `-expect-version` refusal that leaves 0.2.0 installed. The script is parameter-light, runs in a temp scratch, touches nothing a pilot host owns, and re-runs cleanly; running *it* on pilot hosts is still what would tick UPDATE-01. Two drill-scripting traps hit and recorded along the way: the local HTTP server needs an explicit readiness poll before the first fetch, and nested heredocs must use distinct terminators — this repo's docs keep teaching that lesson.

## 28 October 2026 — Guarded binary swap with self-verifying rollback (#13 primitive)

Related work: #13 — the scoped update helpers on Windows and Linux already encode stop→verify→swap→reconnect-watch→restore, but the swap-and-recover core existed only inside those shell/PowerShell scripts, with nothing reusable or testable for platforms without a helper (Termux being the live gap).

`tendril update swap -binary <abs> -staged <abs> [-expect-version V]` now carries that core as Go with tested semantics: the candidate must execute and report its version **before anything moves** (garbage or wrong-version candidates are refused untouched); the current binary is renamed aside to `<name>.tendril-backup` first (Windows: stop the service; running images cannot be replaced), the staged file is installed (with a copy-then-rename fallback across volumes), and the **replaced path** is re-probed — on failure the swap restores the backup and re-probes the restored binary, so recovery never depends on the candidate process having survived. Unit tests pin happy-swap-with-backup, refusal-without-movement, and the tricky middle case: a candidate that answers the pre-swap probe and *then* fails after replacement must end with the prior binary live and proven. Live rehearsal on the dev host ran all four paths with real binaries, including the rollback case (a candidate that reported `9.9.9-mock` once then exited 3 — the tool reported `rolled_back: true`, `prior_version: 0.1.0-dev`, and the binary on disk genuinely answered again afterward). The honest boundary stays in OPERATIONS: the scripts' **broker-reconnect watchdog** remains the layer above this primitive, and it is the part the primitive deliberately does not pretend to cover.

## 28 October 2026 — Dashboard can close another client's terminal session (#18 slice)

Related work: #18 — the operator session-close command (#65) existed CLI-side; the dashboard panel could only watch sessions go idle.

The session panel now carries a **Close** button per live row, wired through the same security envelope as job cancellation: session cookie + CSRF header, ID regex-gated, proxied to the broker's existing close API with the broker's own status codes surfaced (a repeat close honestly shows 404 SESSION_CLOSED rather than the dashboard inventing its own answer). Unit tests pin the four security outcomes (no-CSRF 403, foreign CSRF token under a valid cookie 403, malformed ID 400, unknown sub-operation 405) plus exact forwarding. The live drill ran the whole human path: real attached terminal (a zsh PTY on the dev-host endpoint), browser-authenticated dashboard session minted through the launcher key, Close **without CSRF refused**, Close **with CSRF 200**, session list empty afterwards, endpoint agent alive throughout — with one honest timing caveat: this drill did not re-assert the attached client's exit inside the 3-second observation window (client-side closed-session semantics were drilled separately when #65 landed). Two drill-script bugs surfaced and were fixed rather than papered over: parsing the wrong field name out of the devices output, and Python urllib failing the broker API's TLS negotiation — which is exactly why broker legs in drills should use tendril's own CLI.

## 28 October 2026 — ADB binding gates pinned by CI tests (#11, AND-01)

Related work: #11 — the prior progress report left "wrong-device/revocation/re-pair matrix" open, and AND-01 ("rejects wrong/ambiguous binding or silent privilege fallback") had no executable regression cover on POSIX CI at all: one adb test existed, and it covered argument pinning only.

`TestADBIdentityBindingGates` drives the real `adbIdentity` path with a stub adb and the loopback 5037 probe (skipping cleanly when a real ADB server owns the port) through four outcomes: **wrong device** → `DEVICE_IDENTITY_MISMATCH` on serial before any shell runs; **ambiguous selection** → `DEVICE_OFFLINE`, no execution; **incomplete privilege probe** → `ADB_IDENTITY_UNAVAILABLE` rather than a silently defaulted identity; **full probe** → every recorded field (uid, account, arch, model, home) matches what the phone actually reported, with PID deliberately zero because the ADB route must not claim a local process identity. One stub-script authoring bug surfaced mid-run — an unbalanced `case` clause turned the probe into a parse failure and the wrong gate appeared (`DEVICE_OFFLINE` instead of the identity one); fixed by making the stub emit real partial output, which is also a reminder that a broken stub can *fake* a rejection.

This does not close AND-02/03/04: Doze, reboot, force-stop, revoked-debugging and visible phone outcomes stay device-side. What changed is that the code half of AND-01 now has permanent CI cover on POSIX runners, and the Windows path self-documents as skipped rather than silently passing.

## 28 October 2026 — Proof-first launch openers (bridging to #70)

Related work: #70 review follow-up — the merged `LaunchTicket` primitive previously sent its bearer key blind, trusting whoever answered on the port.

`LaunchTicket` now runs the nonce/HMAC launch-proof before the key is ever sent: fresh 32-byte nonce → listener must HMAC it with the launcher key (`tendril-launch-proof-v1:`) → constant-time compare → only then `POST /api/launch`. A listener that fails the proof never sees the key ("another dashboard may own the port" is the actual error). Servers without the proof route (404) fall back to the direct exchange, so pre-#70 dashboards keep working today and proof-capable ones get the stronger path automatically. Unit tests pin all three paths (honest proof-capable listener, rogue listener returning a wrong proof **with an assertion that the Authorization header never arrived**, 404 fallback). Strongest evidence is cross-implementation and live: the upgraded CLI was run against **a dashboard binary built from the #70 rehearsal tree** — proof handshake completed, the server minted its new `?launch=`-nonce URL, and the ticket redeemed **200** on that dashboard. The feature branch was unchanged; this is main-side preparation so #70 lands onto an already-compatible floor.

## 28 October 2026 — Ubuntu per-user tray completes the #67 consumer set (fifth piece)

Related work: #67 presence — the last unbuilt consumer surface.

`scripts/lab/presence-ubuntu.py`: a system-Python GTK3 + AppIndicator tray for the signed-in Ubuntu desktop (status, Refresh, Open dashboard, Quit tray), with graceful, specific failure when the bindings are absent (`gir1.2-appindicator3-0.1`). Status renders only from the machine's own surfaces — endpoint health page first, dashboard-port probe on controller desktops — mirroring the Windows tray exactly, and "Open dashboard" prefers the shared `tendril dashboard-launch` primitive over opening anything raw. The status core is pure Python and **`--self-test`-able anywhere**: six fixture cases pass on the dev host, and the real `fetch_health`+`render_status` pipeline was drilled against a live health server through the connected → (broker killed) disconnected transition. `presence-ubuntu-autostart.sh install|remove` writes and removes the per-user XDG autostart entry — both directions executed and content-verified here — and the entry's comment states the tray is not the service. One GTK subtlety avoided: menu status updates use `set_label` (GTK 3.10+, Ubuntu ships 3.24) rather than remove/rebuild games with closure-state pitfalls. Honest limits: no Ubuntu desktop reachable from the dev host, so tray visibility, icon behavior and sign-in firing remain device-side items — with the logic and startup paths proven, only the GUI surface itself awaits.

## 28 October 2026 — Windows per-user tray + the launch handshake unified (fourth piece of #67)

Related work: #67 presence — the controller/endpoint desktop tray.

Two moves. **Unification first:** the launch handshake moved out of the CLI into `internal/dashboard` (`LaunchTicket`/`OpenURL`) so shortcut, CLI and tray mint one-use tickets through literally the same code; unit tests pin the launcher-key transport (exact Bearer handling), the state-dir error path, and the refused-launch path; the live CLI re-check after refactor still mints working tickets. **Then the tray:** `tray-windows.ps1` is a WinForms NotifyIcon presence for the signed-in desktop — status line (from the endpoint health page when present; controller desktops fall back to a dashboard-port probe), Refresh, **Open dashboard** (calling `tendril dashboard-launch` — the shared primitive, not a reimplementation), and Quit tray, which exits only the tray and says so. `install-user-tray.ps1`/`uninstall-user-tray.ps1` bind it to the account SID at logon with the same explicit-runtime/limited-privilege guards as the other user tasks; removal never touches services, agents, journals or the dashboard. A deliberate platform call: the Windows tray rides proven PowerShell/WinForms rather than hand-rolled raw-Win32 Go — `x/sys/windows` has no GUI bindings, and inventing ~300 lines of blind `Shell_NotifyIcon` struct plumbing would have been scaffolding with no honest evidence path. Honest limits: no `pwsh` exists on the dev host, so PowerShell is mirror-reviewed only; live desktop verification (tray visible, menu actions real, logon task firing) is a device-side item, and the Ubuntu tray remains unbuilt.

## 28 October 2026 — Termux presence loop on real health transitions (third piece of #67)

Related work: #67 presence — the Android consumer for the health surface.

`scripts/lab/presence-termux.sh`: a foreground loop polling only the endpoint's own loopback health page and maintaining exactly **one** persistent low-priority Termux notification as state moves through connected / registered-but-disconnected / never-registered / agent-not-answering (previous-state notification removed before the new one is raised, keyed by state id). Deliberately pure shell — Termux installs vary and Python is not guaranteed — with `render_health` sourced independently so the state machine is testable anywhere. Evidence split honestly: fixture tests cover the renderer; **live on the dev host**, the loop's exact read+render path produced `connected|tp-ep`, then (broker killed) `disconnected|tp-ep: was registered, now unreachable to the broker`, then (endpoint killed) `down|Tendril agent is not answering...` — all three transitions from a real health server, real process deaths. Notification delivery through the Termux:API add-on and Termux:Boot restart stay device-side verification items; `presence-termux-open.sh` provides the "open my page" action without inventing untested notification-button semantics.

## 28 October 2026 — Endpoint local health surface (second piece of #67)

Related work: #67 presence — the endpoint half of the "endpoint pages report only local agent health; no broker operator credential" constraint.

Endpoints now take `-health 127.0.0.1:<port>`: a loopback-only listener answering `GET /health` (JSON: identity, route, broker target, `connected`, `last_registered`, open terminal sessions, version, start) and `GET /` (plain-text human page). The bind is refused outright for non-loopback addresses, and nothing on the surface touches keys, tokens or operator config — presence on a device reads its own agent, never the broker API. Runner state is honest about transitions: `connected` flips true only after a broker welcome, and flips false when the stream dies while `last_registered` is retained — so a notification can distinguish "connected", "was registered, now down", and "never registered" without any broker query. Live drill: fields correct while attached; after killing the broker, `connected:false` with `last_registered` kept; non-loopback startup refused with a clean rule message (an earlier attempt had masked that proof behind the single-runner lock — same state dir — and was re-run cleanly). Unit test covers the bind refusal and the snapshot contract.

## 28 October 2026 — Shared launch primitive for presence surfaces (first piece of #67)

Related work: #67 desktop tray and Android notification with local dashboard launch (new issue, first contribution).

The new issue asks for a persistent, visible Tendril presence on Windows and Ubuntu desktops (tray) and Android (Termux notification), each with a dashboard action that "reuses owner-authenticated, one-use tickets". Rather than let each platform grow its own copy of the launch handshake, the reusable core landed first: **`tendril dashboard-launch -state <dir> -port <port> [-open=false]`** reads the caller\'s protected launcher key, POSTs `/api/launch` over loopback exactly as the desktop shortcut does, hands the resulting one-use URL to the platform opener (with Termux detection routing to `termux-open-url`), and prints the outcome. Live drill on the dev host: minted URL redeems **200 once and 401 on second use** through the wrapper (one-use semantics survive the new caller), and the opener hand succeeded on a real desktop session. A structural detail surfaced while wiring: the CLI\'s shared preamble constructs a broker client before dispatch, so a dashboard-only command must be exempted — otherwise the first failure is an obscure empty-path open error, not a useful message; it now returns before that preamble with a clear "-state required" check. DASHBOARD.md documents the primitive and tells presence surfaces to call it instead of reimplementing the handshake.

## 28 October 2026 — ConPTY teardown takes the process tree (job object)

Related work: #10 terminal teardown, completing the boundary the process-group fix left open on Windows.

The Unix fix had explicitly left Windows pending: ConPTY `Kill` terminated only the shell *process*, so descendants could outlive the session. Windows has no process groups; the analogue is a **job object** — the shell now starts inside one with `KILL_ON_JOB_CLOSE`, `Kill` calls `TerminateJobObject` (shell *and every descendant*, with single-process fallback if the job cannot be established), and handle cleanup means an endpoint that dies outright still takes its session trees down. The claim ships with machine proof rather than inference: a new test runs on the **Windows CI runner**, types a real foreground `ping -n 120` on a live pseudo console, waits for "Pinging", closes the session, and fails if `tasklist` still lists `ping.exe` — tree death verified on real Windows, not asserted. A Linux-only detail surfaced by the work: `Setctty`/`Ctty` (not `Fctty`) is the uniform `syscall.SysProcAttr` pair across darwin and linux — an early `Fctty` guess failed cross-vet before ever reaching a host.

## 28 October 2026 — Operator session close, and the "no orphans" claim earns its keep

Related work: #10 terminal operations (code through PR #65).

Two things landed together. First, the gap the drills kept exposing: the broker API could close a session, but no CLI could reach it — `tendril session-close -id <id>` now lets an operator end a forgotten or wedged session without the original client. Second, and less expected: the drill **caught an old documentation claim in a lie**. OPERATIONS said a running `sleep` died with the stream, "no orphan" — but measuring precisely (matching on the process `comm`, after command-line greps had matched the harness itself) showed the child *surviving* teardown, reparented to init: the endpoint killed only the shell process, and BSD PTYs never signal the foreground group of a closed master. The shell now starts as its own session and process-group leader with the PTY as controlling terminal (per-OS `Setsid`/`Setctty`), and teardown kills the **process group**. Post-fix live observation: operator close leaves no orphan, and — a bonus of real controlling-terminal semantics — **Ctrl-C now reaches the foreground job**: ^C killed a running sleep while the shell lived on to run the next command (the ^C echo, the dead child and the surviving shell were all captured). Honest boundary kept: Windows ConPTY teardown still terminates only the shell process; child-tree behavior there is documented as pending, not assumed.

## 28 October 2026 — Windows signed-in-session companion scaffolding (user route)

Related work: #10 (WIN-01 companion).

Added the companion installation path without touching protocol or endpoint code: a second route (`user`) of the same logical device, run by an at-logon scheduled task bound explicitly to the selected account's SID and runtime — session selection is a task principal, never an inference from the service identity or console state. The scripts mirror the already-proven ADB task pattern (SID translation, explicit-runtime guard for other accounts, ACL allow-list of account/SYSTEM/Administrators, no auto-start at registration, uninstall that keeps enrollment/keys/state). Identity of the companion is simply what the endpoint reports at hello — the signed-in account — and offline semantics while the user is logged out reuse existing device-unavailable behavior with no silent route fallback. Honest limits: **no Windows host was available here**, so this is scaffolding plus pattern-match evidence; the WIN-01 live logon drill (verify reported account, files under that user, unavailable-on-logout, no identity change) remains the owner's acceptance step, and PowerShell parse checks ran only as careful mirrors (no `pwsh` on the dev host).

## 28 October 2026 — Dashboard device cards show certificate expiry

Related work: #14 identity visibility on the #18 surface.

`cert_not_after` (recorded since the renewal work) now renders on each device card as "Cert expires", turning amber inside the 30-day renewal window — the state where a healthy endpoint should already have self-renewed, so amber means "look here". Evidence: JS syntax check, dashboard package tests, embedded-asset proof (the running dashboard serves the updated `app.js`/`style.css` — grepped from live responses), and the `/api/devices` lane delivering the field for an attached endpoint (`cert_not_after` 90 days out, online). One misread was corrected on the way: earlier probes treated `len()` of the `{"devices": [...]}` wrapper as a device count; this round re-derived the lane's actual shape before claiming what it carries.

## 28 October 2026 — Dashboard boundary re-verified live, script-first

Related work: #18 acceptance support.

The dashboard listener/session/CSRF boundary was re-drilled on the dev host with `curl` instead of a browser: anonymous API `401`; foreign `Host` `403`; `POST /api/launch` rejects any `Origin`/`Sec-Fetch-Site` (web pages can never mint launch tickets) and wrong launcher keys (`401`); the one-time code from `/api/launch` exchanges at `/api/session` for an HttpOnly SameSite=Strict cookie plus CSRF; job POST without `X-Tendril-CSRF` `403`, with it **`202`** through broker to the device; foreign `Origin` on GET `403`; `/api/sessions` proxies the live-session list (`{"sessions":[]}` with a terminal panel attached but no sessions open). The drill caught a payload-contract subtlety worth knowing: hand-rolled submissions must carry `version` and `timeout_ms` — the web app fills them, and omitting them answers `400`, which briefly reads like a rejection of the request path itself. This is dev-host evidence for the boundary items; the browser render drill on pilot endpoints stays with the owner.

## 28 October 2026 — Re-enrollment of a known logical device actually works

Related work: the revocation/re-enrollment rungs of #14.

The identity ladder had a broken rung that no unit path had touched: completing enrollment for a device whose record already existed hit a bare SQL INSERT — a UNIQUE-constraint error — so re-enrolling the same logical device on the same broker simply failed, even though the ticket handler explicitly *supports* claiming an existing `device_id`. One line: INSERT now merges (same upsert as everywhere else), which also makes re-enrollment clear revocation — explicit re-admission — while durable job history (keyed by request ID, untouched) survives.

Evidence beyond the unit test is a **live ladder on the dev host**: job succeeds → `revoke` → submission answered `PERMISSION_DENIED` → re-enroll ticket for the same `device_id` → endpoint removes its certificate and re-arms `token_file` (it clears the token after enrollment on purpose) → same device ID back online, `revoked: false`, fresh 90-day cert, new job succeeds. The ladder also *taught* the operator procedure as it went: a bare ticket does not re-admit (completion does); the endpoint refuses a token whose recorded CSR does not match the local key (safe retry binding — keep the key to reissue, remove key + `enrollment.csr` to rotate keys); and reusing a request ID idempotently replays the stored job, briefly hiding a revocation answer that a fresh request ID exposed correctly.

## 28 October 2026 — Installed scheduled broker snapshots with retention

Related work: the snapshot half of #14 backup/restore operations (also #12 packaging ergonomics).

Backup and restore tooling existed but scheduling was prose. It is now an installed helper on both broker platforms: a Windows daily task under SYSTEM and a systemd timer (daily with jitter and `Persistent=true` catch-up), each running a snapshot body with **retention** — newest N survive, older files in the snapshot namespace go — and uninstall helpers that remove the schedule while explicitly retaining snapshot files as operator data. A `--test-interval` knob makes the timer rehearsable on a fresh host instead of waiting for 02:30.

Evidence from a real systemd container (Ubuntu 24.04): broker online, `install-host-backup-timer.sh --test-interval 10 -keep 1` fired the oneshot service (journald logged two successful snapshot runs), retention kept exactly the newest file and removed the older one, `uninstall-host-backup-timer.sh` left no units but kept the snapshot, and a **restore drill from a scheduled snapshot succeeded** (fresh state directory with CA, db and config). The Windows pair follows the established task-installer conventions but is code-review-only here (no local PowerShell; the live task drill stays with the pilot host). Rebuilding the container image surfaced two honest notes: Ubuntu 24.04 images have no `/sbin/init` symlink (systemd runs directly), and container timer cadence is its own animal — retention was judged from what survived, not from counting fires.

## 28 October 2026 — Connection liveness: heartbeat frames and honest disconnect stamps

Related work: device-status honesty across #4/#14.

Two accuracy gaps closed. First, `last_seen` was only written at connect/ready, so a device online for a week and then unplugged kept showing its connect time as "seen" — the stream-death path now stamps the real disconnect moment. Second, the protocol accepted `heartbeat` frames that no one sent: endpoints now send one every 30 seconds, keeping NAT paths warm on private networks and putting every idle stream through the broker's version/epoch/revocation checks.

Evidence: a broker test establishes a ready stream, sends a heartbeat (accepted, stream alive), drops the stream, and asserts `last_seen` moved past connect time with the device offline. A live lab run idled an endpoint past two heartbeat ticks: a post-idle job returned succeeded with its expected marker and the endpoint log showed exactly one registration — heartbeats don't disturb the connection. (The NAT benefit itself is an operational claim; a private LAN cannot demonstrate translation loss.)

## 28 October 2026 — In-flight device certificate renewal

Related work: the identity-lifecycle half of #14.

Endpoints used to hold 90-day certificates with no renewal path: a device offline past expiry needed manual re-enrollment, and nothing about certificate state was visible. Now an endpoint requests renewal over its own mTLS stream when fewer than 30 days remain (checked at connect and every six hours); the broker reissues from the **verified peer certificate** — identity and public key come from the handshake, not from frame content — re-checks revocation against the live store, and stamps `cert_not_after` on the device record where `tendril devices` shows it. The endpoint replaces its cert file write-then-rename, refuses an identity switch or an unpairable/expired chain, and serves the new chain on the next dial via a client-certificate callback rather than a rebuilt TLS config.

Evidence: a broker stream test asserts the reissued chain (identity preserved, expiry extended, public key identical, verifies against the broker CA), the stamped device record, and that **revocation reaches the renewal path** (renew after revoke kills the stream). Endpoint unit tests cover the 30-day window boundary, apply/swap, temp-file hygiene, and refusal of an identity-changed certificate. A live enrollment run showed `cert_not_after` ≈ 90 days out on the fresh device record. The owner-side drill (real expiry, renewal failure, re-enrollment) remains, as designed.

## 28 October 2026 — MCP adapter gains `session_status`

Related work: agent-side parity for the #18 session surface.

The MCP adapter now answers `session_status` with the broker's live-session listing — the same view `tendril sessions` and the dashboard use. The tool description states the semantics agents get wrong: entries appearing and vanishing *is* the lifecycle; absence after presence means closed, not lost, since sessions are never journaled or replayed. Evidence: live JSON-RPC smoke through the real adapter (`initialize` → `tools/call session_status`) returned `{"sessions":[]}` with structured content against a running broker. During the check the repo's classic trap reappeared — a `go build && … && nohup … &` chain backgrounded *itself*, and a stale `bin/` answered `unknown tool` before the rebuild.

## 28 October 2026 — Live terminal resize and a real client-API bug

Related work: terminal polish for #10.

`tendril terminal` now opens at the attached terminal's real geometry and forwards every subsequent window-size change (SIGWINCH on Unix clients; Windows consoles carry no such signal and stay as opened). The end-to-end proof drives the CLI under a Python-owned PTY: prompt observed, `stty size` answers `40 120` from auto-detection, the harness resizes the PTY mid-session, and `stty size` then answers **`30 100`** — geometry crossing client → broker → endpoint PTY live.

The resize path exposed a genuine latent client bug: `Client.Call` with `out=nil` failed with `json: Unmarshal(nil)` **after** the request had already succeeded. Every `SessionInput`, `SessionResize` and `SessionClose` from the CLI therefore reported failure spuriously — and worse, the terminal's stdin goroutine treats a SessionInput error as terminal, so the *first typed keystroke* silently ended local input while the session stayed open server-side. Earlier scripted sessions looked fine precisely because the POSTs took effect server-side despite the fake error — a nice illustration of why side effects must not be the only thing a test observes. Fixed in `internal/client`: a nil-out call answers with the status code only.

## 28 October 2026 — Session visibility: broker listing, `tendril sessions`, dashboard panel

Related work: #18 (dashboard) serving the reality of #10 sessions.

Terminal sessions are deliberately invisible to the journal, which made them invisible to operators too. The broker now exposes `GET /v1/sessions` — live shells only (entries awaiting a poller's observation of death are filtered out) with device, route, idle seconds, dropped-output counter and outstanding output frames; `tendril sessions` prints it; the dashboard gained a Terminal sessions panel fed by the same API.

Evidence: a broker test covers empty list, creation visibility, fields and post-close absence; a live dev-host lab captured the CLI showing one session (idle 1s, zero drops) mid-session and an empty list after it ended. The probe itself needed honesty: an earlier scripted run kept showing `[]` because the CLI closes a session at stdin EOF — the tool was right, my test shape was wrong (hold stdin to keep a session open).

## 28 October 2026 — Async input writers and idempotent session teardown

Related work: follow-up to the input risk recorded in the ConPTY entry, #10.

Endpoint keystroke handling moved off the device stream loop: each session owns a 64-deep input queue drained by a dedicated writer goroutine, so a shell that stops consuming its input pipe sheds overflow with explicit `SESSION_INPUT_DROPPED` error frames (counted, not silent) instead of stalling the whole connection. Teardown became path-order-independent with distinct kill/close-queue/cleanup one-shots — which also fixed a latent bug the rewrite exposed: the shared `sync.Once` used by the backpressure kill meant a killed session never reached backend cleanup (leaked pty handles). `stop()` closes the queue, kills, gives a stalled writer a two-second grace (a killed process unblocks the pipe write), then cleans once.

Evidence: a stall-injection unit test proves shedding at overflow, prompt teardown despite a blocked writer, exactly-one kill and cleanup across interleaved paths, and the Once regression directly; the live dev-host lab re-ran a full scripted PTY session through the new path (marker observed twice: echo plus result). Builds and vets green on darwin/windows/linux/freebsd.

## 28 October 2026 — ConPTY input leg proven: type after the prompt

Related work: follow-up to #47's open input caveat, #10.

The interactive leg was never broken: keystrokes written to the ConPTY input pipe *before the child has a console input reader* are simply swallowed. The Windows CI test now types only after the drawn prompt appears in the output stream — banner, prompt, typed `echo`, executed marker and clean exit all observed on the Windows runner, closing the caveat with evidence rather than hand-waving. The CLI gained the matching mitigation: `tendril terminal` holds client stdin until the first device output frame (three-second grace, then pass through), mirroring what a real operator's terminal does naturally.

## 28 October 2026 — ConPTY terminal sessions for Windows endpoints

Related work: second platform slice of #10.

Session handling moved behind one `ptyBackend` interface (start/write/read/resize/kill/wait/cleanup): Unix keeps its classic PTY, and a new CGO-free Windows backend drives ConPTY directly — inheritable pipe ends, `CreatePseudoConsole`, spawn via `StartupInfoEx` with `PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE` carrying the HPCON **by value**, null std handles with `STARTF_USESTDHANDLES`, and direct `ReadFile`/`WriteFile` — mirroring the reference implementations after blind guesses produced silent children. A ConPTY outlives its child, so unlike a Unix PTY the output pipe never EOFs at shell exit: the pump now races the read against process exit with a short flush window, or finished sessions would hang forever.

Evidence and honesty: the Windows CI runners execute the real test — powershell spawned on a pseudo console, executed marker bytes in the stream, clean exit status 0, session map drained (windows job, not ubuntu). **The interactive input leg is not proven**: cmd printed its banner under CI but ignored a typed `echo`; one diagnostic attempt (PeekNamedPipe via a lazy proc call) hung the suite and was removed as diagnostic noise. Treat Windows typing as unproven pending a live-host drill; the same write path works on Unix PTYs.

Residual risk noted for the next Windows pass: endpoint `WriteInput` uses synchronous `WriteFile` on the ConPTY input pipe — if the server stalls, the device stream loop stalls with it; consider an async input writer with the usual drop-detection.

## 28 October 2026 — Terminal sessions end-to-end: broker relay and `tendril terminal`## 28 October 2026 — Terminal sessions end-to-end: broker relay and `tendril terminal`

Related work: second slice of #10; completes the Unix interactive path.

The broker now relays session frames between a polling client and the device stream (`/v1/sessions` create/input/resize/close + long-poll outside the global registry lock), caps 64 live sessions, ends sessions idle over 30 minutes, and sheds output (never keystrokes) from stalled pollers. `tendril terminal` attaches: raw mode on a local TTY, Ctrl-] detaches and closes, non-TTY stdin pipes work for scripted sessions. Polled frames carry their raw bytes — the first relay test caught my poll implementation dropping `Message.Data`, exactly the kind of detail a green handshake-only test would hide. Enroll's capability vocabulary gained `terminal`.

Evidence (dev host lab): a real session against an enrolled endpoint showed zsh's full prompt stream, PTY echo of typed input, and **`stty size` replying `40 120`** — client -cols/-rows reached the device PTY end to end. Killing the broker mid-session closed the client within one poll; the endpoint's teardown killed the session's running `sleep` (no orphan process), and a fresh session worked after the broker came back. Broker relay test drives the full mTLS stream: capability refusal (403), offline refusal (409), open→open-ack→output with bytes, input payload intact, one-time closed observation, input-after-close 404. The relay test also exposed an honest ordering subtlety: `ready` is processed asynchronously, so asserting capability gates right after a test-side handshake races — the test now waits for the ready flip rather than sleeping a magic number.

## 28 October 2026 — Unix PTY terminal sessions (endpoint side)

Related work: first slice of #10 (interactive terminals).

Protocol gains a multiplexed `session` frame (open/input/output/resize/close/closed/error) carried on the device stream; endpoint sessions live deliberately **outside** the durable journal — keystrokes are not audit records, and a reconnect *closes* sessions rather than replaying them. Opening requires the explicit `terminal` capability; size bounds (≤1000×1000) and a 16-session cap bound resources; a stuck output consumer ends its own session rather than wedging the stream loop. Per-OS backends: Linux via raw ptmx ioctls (CGO-free, cross-compiles for Termux), macOS via libc `grantpt/unlockpt/ptsname` (raw ioctls alone leave the slave EACCES — root-caused with a minimal repro), Windows and other platforms report `SESSION_UNSUPPORTED` until ConPTY lands.

Evidence: the unit test drives the real PTY loop end-to-end — open-ack, typed input echoed by the terminal (proof it is a pty, not pipes), executed output, clean `exit` with exit code 0, session-map cleanup, and the capability refusal path. Builds and vets clean for windows/linux/freebsd; darwin cgo path exercised by the test. Broker relay, CLI and dashboard surfaces for sessions are the next slice; ConPTY and the Windows user-session companion remain open on the issue.

## 28 October 2026 — Transfer progress channel

Related work: completes the storage item named in HANDOVER for #7.

Chunked transfers already persisted resume offsets, but nothing let an operator or agent *watch* a transfer in flight from outside the client call. `GET /v1/transfers` now lists transfer records newest-first with live in-memory offsets merged over the last persisted values; `tendril transfers` wraps it, the MCP adapter gained `transfer_status` (list or one by ID), and the dashboard gained a Transfers panel showing staged transfers with advancing byte counts.

Evidence: broker unit pins the list order and live-offset merge; live dev host ran a 60 MB upload and polled from a second process — the list showed `staged 13.7 MB / 60 MB` mid-flight and `succeeded 60 MB / 60 MB` after, while the upload client's own output recorded the same transfer. Full suite 6 packages; windows vet clean; dashboard JS parses (browser check remains pilot-side).

## 28 October 2026 — Endpoint replay-journal retention

Related work: bounded storage for #7 (journal cleanup was the named gap in HANDOVER).

Endpoint journals previously retained every accepted job forever, so a busy endpoint eventually hit the 1000-record cap and refused new work with RESOURCE_LIMIT. The protocol Job now carries an `acked_seq` mark that endpoints write when the broker acknowledges a replayed or live record — durable proof the broker already holds that outcome. Journals prune only terminal records that are acknowledged at their final sequence and older than a retention window (`journal_retention_hours`, default 720): pruned at open, hourly while running, and on demand when a full journal would otherwise refuse work. Unacknowledged and non-terminal records are never touched, preserving the rule that reconnection replays retained records and ambiguous outcomes stay recoverable.

Evidence: unit test asserts the prune predicate exactly (old-acked terminal pruned; fresh, unacked, partially-acked-by-older-seq, and non-terminal all kept) and that ack marks survive reopen; live dev-host probe showed real wire acks landing in journal files (`acked_seq: 4` on both a fresh and a replayed-then-acked record), then a restart with a 1 h window and backdated records pruned both (journal emptied) while the endpoint stayed online and the next job succeeded. Restart-recovery conversion (non-terminal → failed/outcome_unknown) still happens before pruning, so crash outcomes keep their fresh timestamps and stay in the window.

## 28 October 2026 — Build version reporting for fleet visibility

Related work: supports #15 (release identity) and the update rehearsals in #13.

`protocol.BuildVersion` became a linker-stampable variable, and every endpoint announces its build version in the connect handshake; the broker records the last-announced value per device. `tendril devices` and the dashboard device list show it (empty means an endpoint older than version reporting), giving operators a direct way to confirm which binaries the fleet actually runs — the visibility update rehearsals need for "did that endpoint really take the new release". `tendril version`, `tendril-host -version` and `tendril-endpoint -version` report the same identity plus the wire protocol version. OPERATIONS documents the release ldflags stamp. Version reporting is observation only — the wire gate remains the protocol version — and old binaries simply report nothing rather than being refused.

Evidence (live dev host): one endpoint started from a version-stamped build and one from the unstamped dev build; the device list showed the stamped version on the first and empty on the second, and `tendril version` printed the stamped identity with wire protocol 0.1. Broker test asserts the announced version is recorded and surfaced through the device list. Full suite 6 packages; `GOOS=windows` vet clean. The dashboard label change is code-reviewed; browser verification remains pilot-side.

## 28 October 2026 — Broker identity fencing across hosts

Related work: #14 (the cross-host half of duplicate-restored-broker protection).

Each broker installation now carries a persistent `broker_id` (generated at init, self-healed and persisted at Open for pre-fencing configurations) and announces it in every welcome message. Each endpoint remembers the broker identity it last served in its state directory and refuses a handshake where the same CA answers with a different identity — "BROKER_IDENTITY_MISMATCH" naming both IDs and pointing at the remediation — instead of silently serving a duplicate restored copy. Switching deliberately requires `"allow_broker_change": true` in the endpoint configuration, making a legitimate restore-onto-new-host an explicit, verified operator decision. Legacy brokers that announce no identity are accepted unchanged.

Evidence (live dev host, two broker processes sharing one CA with distinct IDs and the store copied across as a restore archive carries it): the endpoint served broker A and recorded its identity; with A stopped and B (same CA, different broker_id, same store) answering, the endpoint refused every reconnect with the explicit mismatch error and stayed offline on B's device list; after setting the opt-in and restarting the endpoint, it registered with B and came online. Unit coverage: first-contact persistence, same-identity pass, legacy-broker pass, refusal on change, opt-in acceptance plus re-persistence. The fence is identity-level, not lease-level: it prevents an endpoint from quietly following a stale restored broker, but does not arbitrate in-flight request handling if both brokers somehow face the same endpoint simultaneously.

## 28 October 2026 — Update helpers verify reconnection and roll back independently

Related work: #13 (the independent-recovery half; issue was briefly auto-closed by a magic keyword in a PR body and reopened with an explanation).

The endpoint now logs `registered with broker: device=... route=... epoch=...` at the moment its stream completes the handshake and journal replay — an operator-visible reconnect signal. `update-linux-endpoint.sh` gained `--verify [DEVICE_ID]`: after the swap it watches the unit journal for that line up to 30 s; if the signed-and-installed candidate never re-registers, the previous binary is restored and its own re-registration is verified too (independent recovery, not just "the service started"). The Windows service update passes `-VerifyConfig <client.json> -VerifyDevice <name>` and polls the controller device list for the same guarantee, verifying recovery after rollback as well. Scripts README and OPERATIONS record the signal and the rehearsal semantics.

Evidence (real systemd, inside a Linux container against the dev-host broker over the bridge CIDR): a deliberately broken but validly signed candidate passed the signed gate, replaced the running binary, never registered — the helper rolled back within the 30 s window and confirmed the previous binary re-registered (helper output plus the controller device list showing the device online again). A good signed candidate then upgraded cleanly: verification passed, backup recorded, controller device list online, and a post-update exec job succeeded on the new binary. Not yet exercised: the Windows variant on an installed service (no PowerShell runtime on the dev host; syntax reviewed manually) and pilot-host rehearsals.

## 28 October 2026 — Broker backup, same-identity restore and single-instance lock

Related work: #14 (RESTORE-01 development half).

`tendril-host backup` writes one 0600 snapshot of the durable store (online SQLite `VACUUM INTO`, consistent while the broker runs in WAL) plus CA, server certificate, keys, operator token and host config; `tendril-host restore` extracts it into a fresh directory and refuses to clobber a non-empty one. The CA is the broker identity, so a restored broker is the same broker: enrolled endpoints reconnect on their own and stored job records replay — a resubmitted old request ID returns the durable result without re-executing. A new per-state-directory OS lock (flock; exclusive-handle on Windows) makes a second broker on the same state directory exit immediately with an explicit owner message; `Host.Close()` releases it and tests now use it. OPERATIONS documents the commands and the honest limit: the lock stops double-running on one state directory, not two brokers sharing one CA on different hosts — that remains operator discipline (stop the old broker before restoring elsewhere).

Evidence (live dev host): with a broker and endpoint connected and one durable succeeded job, an online backup produced a 3.5 KB snapshot; starting a second broker on the same state directory was refused; the snapshot was restored to a fresh directory and the restored broker accepted the still-running endpoint's reconnect (same device identity online again); resubmitting the original request ID replayed the stored result and the endpoint showed no re-execution. Unit coverage: lock refuse/re-open-after-Close, backup no-overwrite, restore into non-empty refusal, and round-trip identity/credential/device/job preservation. Installed-service restore on pilot hosts is not yet exercised; scheduled snapshot cadence is an operator procedure.

## 28 October 2026 — Revocation reconciliation and certificate expiry regression

Related work: #14 (revocation/expiry half; backup/restore stays open).

Revocation now reconciles the jobs a revoked identity can no longer report: queued work that never dispatched becomes `cancelled`, dispatched or running work becomes `outcome_unknown` in the same request. Previously such jobs sat non-terminal forever, since the retention sweep never touches non-terminal records. A new broker regression proves mTLS refuses an expired device certificate at the handshake (valid certificate connects; expired one fails with an expiry error), pinning the claim that expiry forces reconnection/re-enrollment rather than silent continuation. MVP.md and OPERATIONS.md gained the exact revocation semantics, the disconnected-endpoint limit (a running OS process is not stopped and its result may never arrive), three-month endpoint certificate lifetimes with expiry enforced per handshake, and the current remedy — explicit re-enrollment — including that enrollment CSRs sit beside the endpoint config file so each endpoint needs its own config directory.

Evidence (live dev-host broker+endpoints): revoke mid-flight ended the stream within the request, endpoint reconnects logged explicit refusals, a later submission was denied, an explicitly re-enrolled endpoint came online as a new identity while the old record stayed revoked, and the abandoned running job settled to `outcome_unknown` seconds after revoke (an earlier observation of the same probe had shown it stuck at `running` — the gap this change closes). Unit coverage exercises the reconciliation matrix (queued→cancelled, accepted/running→outcome_unknown, terminal and other-device jobs untouched) and the certificate expiry handshake.

Not yet done for this issue: offline certificate-expiry and renewal-failure exercise on installed routes, broker backup/restore reconciliation (RESTORE-01), and duplicate-restored-broker protection; certificate rotation (as opposed to re-enrollment) remains unimplemented.

## 28 October 2026 — Signed gate inside the update helpers

Related work: #13 (applying verified artifacts; independent reconnect recovery stays open).

`tendril update verify-binary` now proves a staged local file is exactly the signed manifest's artifact for the local os/arch (policy first, then streaming SHA-256 and size). The scoped update helpers gained optional signed-gate parameters — `-Envelope`/`-PubKey` for the Windows host and endpoint updaters, `--envelope`/`--pubkey`/`--tendril-cli` for the Linux updater — and run that check against the staged replacement before any service is stopped; rejection exits with UPDATE_GATE_REJECTED and the running service untouched. The Windows path requires the tendril CLI staged next to the candidate, keeping verification on the target rather than trusting the operator's word.

Evidence: unit checks cover the exact candidate, missing platform, missing file, truncated candidate and policy-before-hash ordering. On the dev host the gate admitted a 17 MB candidate signed for the local platform and refused a truncated copy and an unrelated 40 MB file with UPDATE_CANDIDATE_MISMATCH naming both hashes and sizes. Shell helper syntax verified; PowerShell helpers could not execute here, so the gated update paths await pilot use on real services — that live observation, plus the independent recovery loop for candidates that never reconnect (recovery today is the helpers' same-process rollback), is what still keeps UPDATE-01's second bullet open.

## 28 October 2026 — Signed update manifests

Related work: #13 (the manifest/signature half of UPDATE-01; service application and recovery stay open).

A signed release manifest contract now exists: an operator Ed25519 keypair (`tendril update keygen`, key file written 0600), a manifest naming version, built/expiry times and per-os/arch artifacts with SHA-256 and size, and an envelope combining both (`tendril update sign`). `tendril update verify` gates an installer: it validates the manifest shape, checks the signature against the pinned public key, rejects expired releases and downgrades below the running build unless an explicit flag admits them, and admits equal versions for reinstall. `tendril update fetch` then stages only the artifact matching the local os/arch with a streaming hash check, deleting the staged file on mismatch.

Evidence: a real CLI round on the dev host — keygen, signing a manifest for a 17 MB endpoint binary, verification, and fetch over HTTP produced byte-identical staged output; tampering the signed manifest produced UPDATE_UNTRUSTED, a properly re-signed older version produced UPDATE_DOWNGRADE (admitted with the explicit flag), and a served file not matching the manifest produced UPDATE_HASH_MISMATCH with the staged file removed. Unit checks cover version ordering including pre-release tags, duplicate artifacts, expiry and key-file shape.

Not yet implemented: applying a verified artifact through the service update helpers, and the independent recovery loop when a candidate never starts or reconnects (UPDATE-01's second bullet); signature custody ceremony remains an operator procedure.

## 28 October 2026 — Uninstall helpers with explicit data choices

Related work: #12 (uninstall/data-choices part of acceptance item 3; the installed-route observation remains with the pilot).

Added uninstall helpers symmetric with each installer: Windows (`uninstall-controller-host.ps1`, `uninstall-windows-endpoint.ps1`, `uninstall-adb-task.ps1`) stop and remove only the owned service, firewall rule or scheduled task, waiting out asynchronous service deletion; the Ubuntu helper disables, removes and resets the systemd unit before touching files; the Termux helper stops the endpoint and removes binaries plus the boot entry. On every platform state, keys and journals are retained by default, preserving the enrolled identity, and only the explicit removal flag (`-RemoveState` / `--remove-state`) deletes them and ends enrollment. The endpoint helper reads the configured state directory from the config and refuses paths outside the reviewed runtime root or with reparse points; the Linux helper re-checks that the unit is fully unloaded before removing files. OPERATIONS.md gained an "Uninstall and data choices" section, including that uninstalling does not revoke the broker-side device record and stale devices need review on the controller; both script READMEs document the flags.

Evidence so far: shell helpers pass `bash -n`; installer-to-uninstaller symmetry (names, paths, runtime roots, firewall rule name, task name, unit name and boot entry) was verified by line-by-line comparison against the installers that produced the live installations. The PowerShell helpers could not be executed on the dev host (no PowerShell there), so all five helpers still await an actual uninstall/install-round on the pilot's Windows controller/endpoint, Ubuntu endpoint and Termux phone; that observation is exactly what acceptance item 3 gates on.

Not part of this slice: production MSI/apt packaging, reboot/logon startup re-verification after uninstall, and distribution lifecycle (issues tracked within #12).

## 28 October 2026 — MCP transfer tools

Related work: #9 (agent surface for resumable transfers; the tool payloads stay out of model context per the issue scope).

Upload and download loops moved into `internal/client` so the CLI and the MCP adapter share one implementation. The MCP server gains `transfer_upload` and `transfer_download`: they accept paths plus finalization options, return a bounded transfer view (ID, state, size, offset, hash, expiry) with no file payload bytes, and attach a resume note so recovery reuses the request ID instead of inventing one. `files_write` also gained the `expected_sha256` compare-and-swap argument that the protocol has carried since the compare-and-swap entry; its stale "not implemented" description was corrected.

Evidence: a real MCP stdio session against a live broker and endpoint uploaded a 12 MiB random file and downloaded it back, both `succeeded`; the returned local file passed `shasum -a 256 -c` against the original and the endpoint-side hash matched the tool-reported source hash. A write to an endpoint lacking the files.write capability was refused through the MCP error channel, confirming grant enforcement on the new call path. The CAS argument forwarding is one protocol field pass-through covered by the compare-and-swap checks from that entry; it was not separately exercised against a content mismatch over MCP.

Not yet verified: MCP transfer behaviour on installed pilot routes; very large MCP transfers block synchronously with no progress channel.

## 28 October 2026 — Cross-volume transfer finalization

Related work: #9 acceptance item 3 (record quota, partial-file and platform-specific finalization behaviour; phone constraints explicit).

Transfer staging lives in the endpoint's state directory, so a target on another volume could previously only fail with a raw cross-device error. Finalization now distinguishes cases: same-volume targets keep atomic placement (exclusive hard-link for create, rename for replace); different-volume targets — a secondary Windows drive or Android shared storage under Termux — stream the staged file to a temporary beside the target and move it in one same-volume step. The cross-volume path is documented as explicitly non-atomic: doubled peak disk, TOCTOU create-conflict race, a `.tendril-copy-*` temporary after a mid-copy crash, and FUSE rename semantics on shared storage rather than a hard atomicity promise. Read-only or unwritable volumes fail explicitly with staged bytes kept retryable. The recorded quota/partial-file rules are now stated together in MVP.md: 20 active transfer records per broker, 4 GiB files, 24-hour staged/partial persistence before expiry.

Evidence: a real upload whose target sat on a read-only external volume first reproduced the raw `cross-device link` failure, then — with the fix — took the copy path and failed explicitly with `read-only file system`, leaving the staged part retryable. Endpoint checks cover copy placement bytes, exclusivity conflict without target change or leaked temporaries, and replace overwrite. Cross-volume error detection maps the platform's own refusal codes (`EXDEV`; Win32 `ERROR_NOT_SAME_FILE`) and builds/vets for both operating systems.

Not yet verified: a successful write to a real second volume (the dev host had no writable secondary volume; the RAM-disk mount needed a password), so the cross-volume success path is proven at the placement function level, not end to end; Android shared-storage finalization remains with the pilot.

## 28 October 2026 — Resumable downloads

Related work: #9 (the download half of FILE-02, completing the transfer direction pair started with uploads).

The `transfer` capability now also serves downloads: the endpoint pins the source file's size and content SHA-256 at open, serves ranged 64 KiB reads over the existing device stream, and re-verifies the source at finalization (`TRANSFER_CHANGED` if it moved mid-transfer). The broker relays reads and exposes `GET /v1/transfers/<id>/data?offset=` as raw bytes with durable offset tracking. The CLI pulls into a `.tendril-part` file, resumes from the partial bytes with the same `-request-id`, verifies the local hash against the pinned value and renames into place without overwriting an existing target. MVP.md, OPERATIONS.md and HANDOVER updated accordingly.

Evidence (native dev-host processes, Go 1.27.3 on macOS arm64): a real 2 GiB download completed in about 17 seconds (~125 MB/s on the dev host); the target measured exactly 2,147,483,648 bytes with SHA-256 identical to the source. A second 2 GiB download was interrupted by `SIGKILL` of the endpoint at ~1.17 GiB pulled; the interruption reported an explicit resume message, and after an endpoint restart the same request ID continued from exactly the interrupted offset and finished with the same byte-exact result. Focused endpoint checks cover open pinning and reopen stability, byte-exact ranged serving, source-change detection and range errors. A serving bug (the read handler using the metadata's stored offset instead of the requested one) was caught by the new test and fixed.

Not yet verified or implemented: MCP transfer tools, a live progress channel, and installed-route Windows/Ubuntu/Android transfer verification, which remains with the pilot. Downloaded content integrity rests on the endpoint's open/final hashes; an endpoint that lies about content is only as trusted as its granted capability.

## 28 October 2026 — Resumable chunked uploads

Related work: #9 (the resumable-transfer half of FILE-02; conflict-aware replacement landed earlier).

`transfer` capability plus chunked broker-mediated uploads: the CLI streams a file up to 4 GiB as 64 KiB chunks; the broker keeps durable transfer records (request-ID dedup, resume offsets, 24-hour expiry) and relays open/chunk/final/abort to the endpoint over the device stream, acknowledging a chunk only after the endpoint has staged it. The endpoint stages under its own state directory where the staged size is the authoritative resume point; re-running with the same `-request-id` resumes, replays are idempotent, gaps are explicit, and finalization verifies size and source SHA-256 before applying the same create-exclusive/replace-rename guarantees as `files.write`. Contract and operations text updated in MVP.md and OPERATIONS.md.

Evidence (native dev-host processes, Go 1.27.3 on macOS arm64): a real 2 GiB upload was interrupted by `SIGKILL` of the endpoint with about 1.07 GiB staged; restarting the endpoint and re-running the same request ID finished the transfer; the target measured exactly 2,147,483,648 bytes and `shasum -a 256 -c` verified it against the source; endpoint staging was fully released at finalization. Focused endpoint checks cover restart adoption by digest, idempotent replay, gap rejection, expiry cleanup, capability enforcement and create-conflict behaviour. A mid-run desync bug (throttled offset persistence versus re-read records) was found by the live run and fixed with an in-memory acknowledged-offset overlay; the first chunk of the 2 GiB run then self-healed through the replay path.

Not yet implemented or verified: the download direction, MCP transfer tools, and a live progress channel; the up-to-4 MiB replay window after a broker restart is implemented but only the endpoint-restart resume is directly observed end to end; throughput on the dev host was about 7 MB/s per stream, and live-route Windows/Ubuntu/Android transfer verification remains with the pilot.

## 28 October 2026 — Broker retention sweep

Related work: #8 (retention cleanup named in that issue's progress notes).

The broker now sweeps its own job store at startup and every six hours: terminal records older than `retention_hours` (default 720) are deleted, then the oldest remaining terminal records are trimmed to the 1,000-job admission cap. Queued/unresolved jobs, devices and endpoint replay journals are never swept; expired enrollment tickets older than a day are removed. Contract recorded in MVP.md and OPERATIONS.md, including the consequence that a swept request ID is accepted again as new work.

Evidence (native dev-host processes, Go 1.27.3 on macOS arm64): unit checks assert exact counts — 1,203 stored jobs sweep to exactly 1,000 with the two aged terminals and the two-hundred-one oldest fresh terminals removed, an 800-hour-old `queued` job retained despite exceeding the age window, one expired ticket removed while a recent one survives, and a purged request ID no longer short-circuits into the retained-job replay reply. A real broker plus endpoint run created two successful jobs, their `updated` fields were aged by two hours directly in SQLite, and the restarted broker logged `retention swept jobs=2 tickets=0` at startup.

Not yet verified: the six-hour periodic tick under long-running installed service operation (startup sweep observed; the ticker shares the same code path), and endpoint-journal cleanup, which remains future work.

## 28 October 2026 — Compare-and-swap file replacement

Related work: #9 first slice (the FILE-01 precondition; transfers and finalization records remain open).

A `files.write` replace may now carry `expected_sha256` (64 lowercase hex). The endpoint hashes the current file immediately before staging and renames only on an exact match; a mismatch or a missing target ends `FILE_CONFLICT` with the current hash reported and the file untouched. The precondition with create-only, malformed digests and over-long digests are rejected at submission. MVP.md records the observe-then-rename guarantee and its residual window honestly: a concurrent write landing between the hash check and the rename can still be overwritten.

Evidence (native dev-host processes, Go 1.27.3 on macOS arm64): real broker plus registered native endpoint — create via the API, then an external on-disk edit by a separate process; a CAS with the stale hash failed `FILE_CONFLICT` (error carried the current hash) and an independent disk read showed the external edit preserved; a CAS with the hash obtained from `files.read` succeeded, disk showed the merged content and the returned SHA matched an independent hash; a malformed digest was rejected `400 INVALID_FILE_WRITE` at submit. Endpoint unit checks cover conflict, missing-target, and successful swap readback; protocol validation covers create combination, length and hex characters. Full suite green locally; Windows/Ubuntu CI pending.

Not yet verified: live behaviour of the precondition on the installed Windows/Android routes, FILE-02 resumable large transfers, and the quota/partial-file/phone-constraint records. #9 stays open.

## 28 October 2026 — Opt-in offline job queue with enforced expiry

Related work: #8 (JOB-06 remaining contract from that issue's progress notes).

Offline submission is still rejected by default. A request may now opt in with `queue_if_offline` (optional `queue_ttl_ms`, 0–24 h, default two minutes); the broker durably stores the job and dispatches it on the route's next connection. The job's start deadline is its queue expiry, so an expired queued job ends `expired` before first execution and can never run later. Cancellation while the route stays offline travels with the queued job. MVP.md records the contract.

Evidence (native dev-host processes, Go 1.27.3 on macOS arm64): real broker plus registered native endpoint with the endpoint stopped at submit time — non-opt-in submission returned `DEVICE_OFFLINE` with no stored job; opted-in submissions returned `202 queued` and an identical re-post reused the same job; a long-TTL `touch` executed only after the endpoint restarted (`succeeded`, marker present on disk); a 4-second-TTL `touch` ended `expired` with "execution did not start" and its marker stayed absent after reconnection (filesystem inspection, not just state); a queued job cancelled while offline ended `cancelled` with no marker. Broker unit checks cover the opt-in requirement, TTL bounds, idempotent requeue and durable cancellation reconciliation on reconnect.

Not yet verified: live-pilot behaviour on the installed routes (phone/Windows/Ubuntu reconnect windows) and the remaining #8 gates (full storage/concurrency exhaustion matrix, retention cleanup).

## 28 October 2026 — Dashboard integration and portable deployment

Related work: #18.

Merged the upstream history-list and dashboard work from PR #21 and PR #22 into PR #23, retaining their contributor history. The product now has one `tendril-dashboard` implementation and one paginated job-list envelope. It preserves captured-byte counts and adapts the upstream HTTP integration and history-durability assertions. The bounded SQL projection excludes output and request payloads before results are decoded.

Review of the original dashboard found that its CSP blocked inline CSRF initialization, polling could reset the execution target, anonymous local requests could mint operator sessions, and ambiguous retries could change the request. The consolidated implementation uses an owner-protected launcher, external scripts, stable selections and an unchanged retained retry envelope. The earlier dev-host HTTP evidence remains useful, but did not exercise those browser paths. The live browser verification described below is against the installed runtime; later byte-count metadata integration is source-tested and has not required a live broker replacement. Browser reload also restored retained history and the authenticated workspace.

Revised product documentation to use generic controller/endpoint roles, parameterized paths and anonymous verification summaries. Removed private deployment identifiers, credential-provider instructions and personal naming/invitation history. Required repository/module links and contributor authorship remain intact. This source cleanup does not itself claim that earlier Git history or externally published descriptions have been rewritten.

The localhost dashboard implementation adds browser-session and CSRF handling, device-route views, retained job history and details, explicit command submission, small-file operations and cancellation. Ambiguous submissions retain their request IDs and payloads for explicit retry; no automatic execution retry is intended. Native output is rendered as text with encoding and truncation information, while downloads preserve retained bytes. A manual Windows-hosted browser run showed real devices/history, retained Ubuntu command output, physical Android Unicode file create/readback with matching digest, and cancelled Ubuntu work with observed process-group termination. The listener and launcher ACL were inspected, and anonymous/foreign-origin requests were rejected. Windows endpoint browser execution and generic scheduled-task installation remain unverified. Broker initialization also now protects both selected directories before generating secrets, rejects unsafe destinations and refuses existing output files; actual Windows ACL regression checks support that change.

## 28 October 2026 — MVP merged and tracking aligned

Related work: PR #17, PR #20, and #18.

The MVP was independently reviewed and merged into `main`. Native Windows and Ubuntu CI and a separate macOS development-host build/vet/test check supported the already recorded installed-system evidence. These checks did not replace real device verification. The earlier native-probe PR #19 was closed as superseded before its code landed. Documentation and backlog references were then aligned with the merge and dashboard dependency.

## 28 October 2026 — Working all-platform MVP

Related work: #16, native build/protocol issues #2/#3, and implemented portions of #7, #8, #11 and #12.

Implemented the Go broker, endpoint, CLI, stdio MCP and public-CSR enrollment helper. Verified a native Windows controller broker, Ubuntu root systemd endpoint, Windows SYSTEM endpoint, genuine Android Termux endpoint and separate paired ADB route. An emulator supplied additional recovery evidence. Endpoint keys remained local and operational data remained outside source control.

Completed real MCP file/execute/readback operations on all three platforms and a Windows → Ubuntu → physical-phone report, including visible phone content. A broker restart during a job, MCP close/reopen and identical request resubmission recovered one original invocation. Emulator transport interruption also preserved one invocation. Windows and Ubuntu deadline checks observed stopped child heartbeats; output quota and create-only conflict checks retained accurate results. Anonymous and ungranted access were rejected, and private listener/firewall boundaries were checked from the LAN.

Review corrected consequential edge cases: expired delivery must reconcile a possibly executed result; pending jobs reserve result space; ambiguous client errors retain recovery IDs; record replays are bounded and validated; CIDR grants must be wholly private; and endpoint replay consumes acknowledgements while uploading retained records. Windows process creation remains suspended until Job Object assignment. Interrupted ADB work remains unknown when only its controller-side client stops.

The first phone viewer launch returned success while displaying access denied. A granted content URI corrected the visible workflow, which was inspected again. Phone screen-off execution and a real parent/child cancellation were verified. Endpoint termination during an emulator job recovered an unknown outcome with one recorded invocation, while the bounded surviving child finished naturally. Temporary settings were restored and package/API security controls were not disabled.

Builds and dependency checks accompany the implementation. Consumed enrollment authorizations and temporary Android bootstrap transport were removed; protected runtime identities and recovery material were retained. Generic installers, signed updates, certificate renewal/rotation, full Android lifecycle, disaster restore, large transfers and interactive sessions remain unfinished. See [MVP](MVP.md) and [Verification](VERIFICATION.md).

## 28 October 2026 — Product foundation

Related work: #1.

Established Tendril as a tool-execution and observation layer for an existing central agent, with Windows, Ubuntu and Android as first-release targets. Android uses Termux shell/files plus a separate paired ADB route. Source and development tracking were placed in a private repository.

Created architecture and protocol contracts, platform boundaries, staged milestone outcomes, a dependency-linked backlog, acceptance criteria, contribution guidance and handover documentation. Separated client, device and execution identity; specified durable launch intent, conservative unknown outcomes and no automatic command replay. That initial planning baseline contained no deployed runtime; later evidence is recorded above.

## 28 October 2026 — Portable agent integration handover

Related work: #6, PR #70.

Added root `handover.md` for an agent consuming an existing Tendril installation, separate from the developer handover. It specifies the stdio process/config boundary, Codex setup, native OpenClaw and conditional paired-node routes, custom-harness tool/schema mapping, CLI fallback and durable request/job recovery. The generic examples keep credentials and deployment inventories outside source control. A receiving agent must discover the installed tools, route grants and broker support; the installed pilot exposes eight tools while current source defines twelve. The MVP tool table now reflects the source additions without implying deployment.

Live direct MCP calls from the active Codex session discovered the enrolled routes and completed identity probes on Windows, Ubuntu and the Android emulator under their expected OS identities. No physical-phone operation or endpoint file mutation was performed in this check. Read-only inspection of the installed OpenClaw 2026.10.4 CLI confirmed native MCP management commands. Actual OpenClaw-to-Tendril and remote paired-node calls remain unverified; no Gateway configuration or service was changed.

Added a Python-standard-library connection checker that initializes one MCP process, discovers tools and calls only `devices`, with bounded output/time and hidden Windows process startup. Its real installed-adapter check completed successfully and exited cleanly; its sanitized report keeps device identifiers, names, raw server logs and credentials out of output. This is a transport/discovery check, not endpoint execution or authorization.

## 28 October 2026 — Vine USB-style identity

Related work: #67, PR #70.

Added a transparent vine-material USB-trident mark, retaining the arrow, circle and square branch tips. The repository README, desktop tray, controller dashboard and endpoint/Android dashboard share the artwork. The generated master is retained with its design brief; size-only exports preserve alpha for the tray, header and browser favicon. The 256-pixel and 32-pixel exports were visually inspected; both real dashboard handlers served the expected PNG sizes with transparent corners. Focused presence/dashboard checks and GUI-subsystem Windows builds succeeded. No execution or launch path changes are part of this branding update; existing installed binaries retain their prior assets until updated. Android's compact Termux notification icon is unchanged.

## 28 October 2026 — Quiet Windows background execution

Related work: #67, PR #70.

The recurring console-window report concerned the controller, which the earlier endpoint-host cleanup had not established. Its ADB availability loop created console clients without Windows suppression. ADB and ordinary native children now request no console and hidden startup; ConPTY retains its pseudoconsole with hidden startup. Job Object containment and captured command output remain intact. The canonical Windows builder emits GUI-subsystem background executables, and interactive task/tray installers reject console binaries. ADB, user-endpoint and standalone dashboard tasks start those binaries directly. The dashboard's direct GUI opener replaces its PowerShell shortcut; configured server logs append inside its protected state directory. The Python MCP helper also avoids console creation.

The installed controller bridge was replaced without changing enrollment or journals, and its existing task now runs the GUI executable directly. A 45-second active-desktop observation recorded actual ADB child processes without a visible console window. The observer confirmed its desktop/session visibility and exited afterward. Original pre-fix windows were not captured, so historical attribution is source-supported rather than directly observed. Real Windows child probes also verified hidden ADB/native/ConPTY startup with working output. A logon/reboot cycle remains unverified; the broker and controller tray were retained.

## 28 October 2026 — Desktop presence and reviewed recovery fixes

Related work: #67, PR #70, and the recovery scope in [Hardening](HARDENING.md).

Windows and Ubuntu now have an unprivileged tray with status, Open dashboard, Refresh, Start at sign-in and Quit. The controller tray hosts the operator dashboard; endpoint trays host a read-only page from a separate sanitized status export. Android uses an ongoing Termux notification with the same launch action. The service keeps running independently of the tray. The dashboard stays on loopback and requires an owner-authorized browser session.

The controller's actual tray/dashboard workflow was confirmed by its user. The Windows endpoint tray ran in the selected interactive account while its endpoint stayed SYSTEM. Ubuntu's native D-Bus registration, Refresh and Quit worked, and its authenticated local page was exercised headlessly; the visible desktop workflow remains unverified because no user desktop was logged in. An Android emulator notification tap opened the rendered Connected page. Later reuse of an existing Chrome tab exposed a fragment-only reconnect failure, so both dashboards now consume fresh launch fragments and avoid duplicate polling. Android also blocked browser launch while Termux was in the background despite the command returning success. Enabling Termux's standard Display over other apps permission through Settings corrected the actual home-screen notification tap. This prerequisite is documented; no global Android policy or physical device was changed.

A local listener impersonation drill found that the launcher could send its protected key before verifying the listener. Launchers now require a fresh nonce/HMAC ownership proof before sending that key. A forged/replayed proof is rejected without disclosing it. Real loopback authentication and the regression fixture confirmed the correction. The controller also keeps devices/jobs usable when an older broker lacks the optional transfer/session views.

Final emulator acceptance repeated the notification launch with Chrome open and after restarting only the tray; the endpoint stayed running. The explicit Open dashboard button preserved the notification. Body taps caused Termux:API to auto-cancel it until the next publication tick, which remains documented. A separate non-authorizing query nonce forces current page assets to load after updates; the authorization ticket stays in the fragment. Native Windows/Ubuntu CI for `e326d6f` passed, while same-tab lifecycle checks remain distinct from the observed Chrome behavior of opening new tabs.

Reviewed fixes cover enrollment key/generation binding, conservative revocation outcomes, restore identity/path fencing, trusted Windows update verification, retention deadlock, transfer quota/final-ack recovery and create-only download protection, and terminal teardown/output delivery. Upstream terminal changes through PR #69 are integrated. Windows session creation now assigns its Job Object before resuming the child; the regression observes the exact spawned descendant rather than unrelated process names.

The installed broker was deliberately retained: adopting the identity changes requires the explicit public-certificate migration in [Hardening](HARDENING.md). Source tests and CI are evidence for those changes, not a claim that they are active in the pilot broker. Sign-in/reboot recovery, visible Ubuntu tray use and physical Android deployment remain open acceptance work. A temporary Windows endpoint setup task was removed after a console-flash report. The user's subsequent report identified the controller as the affected host; the earlier endpoint inspection and temporary absence of new reports did not establish resolution. See the quiet-execution entry above for the corrected diagnosis and observed controller repair. Tray replacement uses a GUI launcher without starting an interactive PowerShell process.

## 28 October 2026 — Offline-queue rules, queued-work durability and capability precedence now rehearsed in CI

Related issues: #8 (offline queue rules), #7 (durability), #4 (capability grants).

`scripts/lab/offline-queue-drill.sh` (fourteenth CI drill) stands up a live lab and pins four contracts that had only unit-test coverage: an offline submit without `queue_if_offline` refuses with the exact 409 `DEVICE_OFFLINE` (zero invocations); a queued job submitted while the endpoint is down **survives a full broker restart** and executes exactly once under the same id on reconnection - the durability claim for *queued* work, which the crash-boundary drill never covered (it starts from accepted/running states); a queue TTL elapsed during the offline window closes as `expired` with `DEADLINE_EXPIRED: execution did not start` and **zero invocations** (the endpoint's durable ledger decides, so late silent execution is a caught regression class); and exec against a known-offline files.read-only device returns the exact `PERMISSION_DENIED`, pinning the admission order (capability before reachability). Authoring note: enrolled-but-never-connected devices do not appear in the device view at all - certificates are issued at first connect - so the capability window briefly connects the second device before taking it offline. Negative controls: a TTL far beyond the offline window makes the expiry window die with `state=succeeded (want expired)`, and flipping the queue flag off makes the 409 window die with "was accepted".

## 28 October 2026 — Uninstall now confirms the stop before deleting anything

Second follow-up to the #112 review (the separately-flagged, pre-existing gap): the script ignored stop errors and deleted after a fixed `sleep 1`, racing a possibly-live endpoint. `uninstall-termux.sh` now signals the exact anchored pattern and polls the same pattern until nothing matches, bounded at 6 seconds; if the endpoint is still there it refuses (`stop not confirmed...: refusing to delete files under a running endpoint`) and exits 1 without touching a single file. The drill adds a SIGTERM-stubborn native fixture: the confirmed version refuses and preserves binaries, boot entry and the live process, while the old fixed-sleep version run through the same drill exits 0 and deletes under a running endpoint - caught red-handed. Kept deliberately modest: no SIGKILL escalation policy is introduced (a launcher-owner product decision); refusal is the safe floor. This commit stacks on `fix/uninstall-equality-selector` (#114) and opens its PR once #114 merges.

## 28 October 2026 — Uninstall selection tightened from substring to full-command equality

Follow-up to the operator review of #112. The owned-process selector merged there still used an **unanchored substring** match: with the exact escaping in place, the same binary run as `-config <intended config.json>.other` matched, and so did an unrelated command merely quoting the whole intended line. Substring ownership is not ownership.

`uninstall-termux.sh` now anchors the escaped binary+config pattern with `^...$` - equality with the launcher's exec shape, nothing else in argv. The drill's fixtures were also corrected on the reviewer's point: they had been `#!/bin/sh` sentinel scripts whose argv carries an interpreter prefix, which would have *forced* the production matcher to stay broad to match its own fixtures; they are now compiled native binaries (one tiny Go sleeper reused per installation). Two decoy classes joined the drill: same-binary-longer-config (the substring trap) and an unrelated long-running process holding the entire intended command line as a data argument (the quoted-text trap). Both must survive; running the drill against the pre-anchor matcher dies exactly on the longer-config decoy.

Two authoring traps recorded: a first version of the quoted-text decoy (`sh -c 'sleep 300 # <line>'`) was silently vacuous because POSIX shells exec-optimize a single external command - the text left argv entirely; the drill now *asserts its own fixture is non-vacuous* (the decoy's argv must literally contain the intended line) before trusting the result. And the CI that would have shown this was blocked by an Actions billing failure on the operator account - a reminder that a 2-second all-red run across both OSes is infrastructure, not code.

## 28 October 2026 — Upload resume across a broker crash realigns its read cursor with the endpoint's authority

Related issues: #9 (resumable transfers), #14 (broker-state durability), #7 (durability semantics).

`scripts/lab/transfer-resume-drill.sh` (fourteenth CI drill) rehearsed resumable transfers against a live endpoint and **found a real bug**. The broker flushes acknowledged transfer offsets to SQLite lazily, so a hard broker kill legitimately rolls the visible staged offset back to the last persisted value; the endpoint's part-file size stays authoritative and its chunk handler dedupes the replayed window ("endpoint idempotency covers the replayed window", as the broker comment says). That held on the endpoint side and failed on the client side: the upload loop treated the transfer offset and its **local read cursor** as the same thing. When a dedupe ack jumped the offset forward past the persisted value, the client kept reading from the stale local position and wrote correct-looking bytes at wrong offsets — the transfer could never complete (`TRANSFER_HASH_MISMATCH` at final). Fix: the client now seeks the source file to each ack's authoritative staged offset before reading the next chunk. Download was already safe by construction (its part file's own size *is* the cursor). Regression test `TestTransferUploadReplayRealignsReadCursor` simulates the rollback window over a fake transfer server; removing the fix makes it fail with `past size`/mismatch.

Live evidence from the drill: upload killed at 1.0s staged 6,422,528/16,777,216 bytes with the destination absent; after the broker kill the persisted offset sat at 4,194,304 (a 2,228,224-byte replay window); the same request id resumed across it and landed with a SHA-256 equal to the source. The drill also pins two truthful details worth recording: the observable offset **overlays the live in-memory value** before the kill, so "durable verbatim" was the wrong expectation (the real invariant is never-ahead + never-lost, with byte-exactness proven by resume), and re-opening a staged transfer requires the device to be connected — the same offline rule as job submission (`DEVICE_OFFLINE: re-open the transfer after the device reconnects`).

## 28 October 2026 — Broker admission quotas now covered at their exact boundaries

Related issues: #7 (durable retention), #4 (broker admission).

`docs/MVP.md` specifies the broker's retention envelope — at most 1,000 stored jobs, and a projection that reserves 2 MiB for every pending/new job against a 128 MiB logical budget, refused with `RESOURCE_LIMIT: broker retention full` — but neither branch had any test. `internal/broker/quota_test.go` pins both at their boundaries: the count ceiling is tested **through an admitting submit** (the admitting request is itself a stored job, so the store lands at exactly 1,000 and the very next submit must be the refused one — an extra seed would have hidden an off-by-one, which is exactly what a first version of the test did); the memory projection is tested with 64 tiny *live* jobs, proving small stored rows do not imply unlimited headroom, and then reconciling those jobs to a terminal state to show the envelope is released rather than ratcheted.

Controls: shifting the count ceiling to 1,001 fails the count test (`got 202` at the 1,000th stored job), and reducing the guard to the count branch alone fails the projection test. A live drill deliberately does not attempt a thousand submits; the quota is asserted at the unit boundary and the offline-queue drill notes it as unrehearsed live.

## 28 October 2026 — Interactive terminal sessions get their first live rehearsal

Related issues: #10 (interactive terminals), #4 (capability grants), #7 (what reconnection replays).

`scripts/lab/terminal-sessions-drill.sh` (fifteenth CI drill) drives the terminal REST surface against a live endpoint through a POSIX PTY. The contracts pinned: a typed line must actually **execute** (the sentinel is `S-$((6+36))`, which terminal echo cannot produce); a resize must reach the PTY, proved by asking the shell itself (`stty size` → `40 100`) rather than trusting the API returning 200 — geometry that never reaches the shell is decorative; close must end the session **and leave no orphan child under the endpoint** (`pgrep -P` on the endpoint pid, with a self-check that a child is visible while attached so the assertion cannot be vacuous); a device without `terminal` is refused `PERMISSION_DENIED` before any PTY work; an offline device is refused `DEVICE_OFFLINE` with the explicit "live ready stream" wording; and device death ends the session for good — the poller sees the close, late input gets `SESSION_CLOSED`/`SESSION_LOST`, and after reconnect the same id is **not resumable** (`404 SESSION_CLOSED`), matching the rule that reconnection replays retained records rather than terminal sessions. Removing the capability clause from the broker makes the capability window die with a `201`, and skipping the resize makes the geometry window die as an invariant.

Two authoring traps worth keeping: the endpoint honours the user's interactive login shell, so a bare `*` in the typed command is **glob-expanded by that shell** (`expr: syntax error`) — the first version's failure was the drill's own command, not the product; and the drill's REST helper initially re-shaped every response into a frames payload, silently discarding the 404 body whose machine token the drill was asserting on. Not rehearsed: Windows ConPTY geometry, the 30-minute idle reap, and the broker's 64-session table cap.

## 28 October 2026 — Terminal session capacity: what a closed session actually releases

Related issues: #10 (interactive terminals).

`docs/MVP.md` promised "further admission fails explicitly when capacity fills" for terminals, but the 64-relay ceiling and its accounting had no test. `internal/broker/sessions_cap_test.go` fills the table through a real device stream and pins three things, the second of which was not obvious from the code comment:

1. The 65th open is refused with its **own** token — `RESOURCE_LIMIT: broker session table full` — distinct from the back-pressure refusal (`device stream busy`), which the test avoids by consuming frames in the background so back-pressure can never masquerade as capacity.
2. **Closing a session does not release its slot.** `listSessions` hides entries "awaiting a poller's observation of death", so the operator view drops to 63 while the table still counts 64 and the next open is still refused. Capacity returns when a **poller drains the closed frame** — that is what deletes the entry — otherwise the idle sweep reaps it after 30 minutes. The contract text in `docs/MVP.md` now says so plainly, because "close" is not what an operator would assume frees capacity.
3. After that drain, a new session is admitted — capacity is released, not ratcheted.

Controls: raising the ceiling to 65 makes the refusal assertion fail with a `201`; removing the delete-on-drain in `pollSession` makes the release assertion fail with `broker session table full`.
# Endpoint receipt and supervised-log follow-up (unreleased)

The endpoint previously stored full request bodies inside its compact receipts.
An acknowledged file-write workload can therefore fill the 32 MiB receipt pool
and block unrelated commands even though the full-result pool can compact. The
follow-up preserves the existing JSON format and the original request for digest
validation and existing broker replay, and removes fixed endpoint receipt count
and byte admission caps. Actual
disk exhaustion, active/unknown records and the full-result bound still matter.
The updater now bounds the running endpoint log at 200 MiB on writes.

This is source-only: the previous endpoint cannot open a journal that exceeds
its own receipt limits, so update rollback must use a compatible version. The broker retains
separate receipt and transfer limits; streaming, durable million-item queuing,
large-workload resource use and a production rollout are not demonstrated.

For the signed-update path, supervisor recovery now scans endpoint journal
entries in bounded batches without a fixed 10,000-record rejection. A single
authenticated supervisor update per route is admitted in the same durable,
unique-request transaction even if unrelated protected broker history is
full; it does not discard the protected records. This does not bypass a disk
failure, authenticate an offline route, or publish a signed artifact.

## Disk-backed transfer backlog (unreleased)

The client now imports JSONL batches into a private SQLite queue in bounded
transactions. A batch is not dispatchable until the entire import is committed;
stable request IDs survive interrupted workers and are reused for retries.
Workers are bounded, conflicting replacements require an expected SHA-256,
and permanent or unclassified failures remain visible for explicit retry. Queue
listing uses a sequence cursor. A local exercise imported a million synthetic
entries, claimed 20 distinct IDs, and retained the remaining backlog; three
real synthetic files were uploaded through an existing broker and verified by
independent SHA-256 readback.

The broker no longer refuses the 1,001st retained transfer and lists history in
database pages rather than loading a truncated 1,000-row set. Its concurrency
bound remains 20; the queue supplies backpressure. This is not evidence of one
million completed remote transfers, automatic dispatcher restart, a console or
MCP queue interface, or qualification of files larger than 4 GiB. Older
components retain their previous file-size ceiling until updated.
