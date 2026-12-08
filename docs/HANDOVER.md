# Tendril handover

> Historical record: earlier issue numbers refer to prior development and are not links to a current public tracker.

## Management address resolution

The management dialer now skips IPv6 link-local answers while retaining the
fail-closed check for every other disallowed address in a mixed lookup. An
all-link-local result and rejected addresses produce actionable diagnostics;
the Windows setup script maps them without exposing arbitrary process output.
Mixed-address and denial regressions, management transport and isolated Windows
setup checks passed. A locally built candidate completed installed pairing and
the receiving harness's MCP health check. Publication and wider qualification
remain separate release steps.

## Co-located Windows update managers (#13, #183; PR #206)

A Windows controller and endpoint can use separate installation-manager service
names while retaining the existing controller name and endpoint supervisor. The
alternate name is fixed and accepted only for an endpoint installation manager.
An installed co-located endpoint completed a signed update and a subsequent
up-to-date check through the typed update operation. Focused tests cover updater
recovery and the service-name boundary; installed crash injection was not run.

The v0.1.15 prerelease contains the runtime change. Its hosted Windows regression
run failed when temporary fixture paths were not canonical; test fixtures now
resolve short-name paths and use a canonical test executable without relaxing
production validation. A full hosted rerun remains a release qualification gate.
The independent installation-manager binary itself is not in the managed file
set; updating that manager through the same workflow remains open under #13.

## Elevated management state creation (#204)

Installed-user acceptance found that an elevated administrator token can create
credential files owned by Administrators, failing the intended strict user-owner
check. New files now receive explicit user ownership and the restricted ACL at
exclusive creation relative to the held private directory. Existing state is
never retagged or weakened. Private creation, replacement, exclusive publication
and path refusal tests passed with both ordinary and elevated human-user tokens.
Management preview.205 is affected; preview.207 carries this fix. Full platform
qualification and repeat installed-user acceptance remain gates for that package.
The v0.1.14 native controller/endpoint release passed both approved platform runs.

## Windows release qualification

An updater probe could race a delayed process start and panic when its deadline
expired before the child existed. Context-owned cancellation now keeps process
creation, termination and output collection under one owner. The client transfer
queue also retains a completed receipt while local writers contend, instead of
abandoning persistence after ten seconds. Focused native Windows regressions
passed, including expired/unresponsive probes and receipt persistence through
cancellation, eleven seconds of contention and database reopen. Full candidate
platform CI and installed rollout still require verification.

## Management setup from a local enrollment (#204)

[SETUP.md](../SETUP.md) is the receiving-agent entry point. The Windows package
now includes the console, MCP adapter and discovery/pair/install/register/verify
script. The controller supplies a separately authorized native management RPC
on its existing private listener. Endpoint enrollment does not confer operator
authority. See [Management bootstrap](MANAGEMENT_BOOTSTRAP.md) for grants,
renewal, revocation, setup repetition and release prerequisites.

Verified disposable real TLS discovery, actual endpoint command/results,
request-ID recovery, grant denial/revocation/re-enrollment, credential renewal,
broker-state reopen and the packaged Windows setup twice with real stdio MCP.
Actual Codex CLI registration retained unrelated settings in an isolated profile.
This branch is stacked on #203. Releases through v0.1.13 lack this workflow.
The compatible v0.1.14 controller is published and its signed update plus a real
endpoint command were verified. Corrected management-package publication,
installed-user setup, a fresh receiving-harness agent turn and desktop WebView
acceptance remain outstanding.

For #183, process supervision now recovers child exits and stale local
heartbeats with retry backoff, preserving journal identity and unknown outcomes.
Windows services configure their own native recovery policy; operator Stop
remains final. See [Automatic updates](AUTOMATIC_UPDATES.md#process-recovery)
for the heartbeat boundary, qualification and platform limits. Delivery must
use the signed installation feed so the supervisor changes with the endpoint.

The signed installation release path covers a co-managed endpoint and
supervisor, plus the Windows broker. The desktop broker action and independent
device channel retain each request across disconnections. The publisher,
grant and feed contracts are in [Automatic updates](AUTOMATIC_UPDATES.md).
An existing signed release can be promoted to the private feed with the
publisher's `--from-release` option. The broker service needs read access to
the published artifacts. Verify downloads using an enrolled manager identity.
Legacy machines require explicit manager provisioning. Platform builds and
fixture tests do not establish deployment coverage.

Device and broker Update buttons show **Checking for updates…** on click.
A matching result shows **No updates found** or confirms installation. The
browser acceptance drill covers the device list, device details and broker
controls. See [Update experience](UPDATE_EXPERIENCE.md).

## Update health during journal replay

For #183 and #192, the endpoint reports how many distinct retained records the
authenticated broker has acknowledged during reconnect. The supervisor grants
more time while that count advances and still requires a fresh Connected
report from the expected child build. The endpoint and supervisor must both
support progress reporting for a replay to extend the deadline.

## Operator sessions

The Windows console recovers a browser session in place while its Windows
operator lease is valid. Windows lock and disconnect revoke the companion.
The browser supports explicit logout and opt-in named OIDC sign-in with MFA
on a separate loopback listener. Both management surfaces enforce idle and
overall deadlines. See [desktop management](DESKTOP_MANAGEMENT.md) and the
[operator configuration](DASHBOARD.md#named-operators-with-sso) for #18.

## Compact console and observed update progress

The update action now starts directly from inventory or device details. It uses
measured artifact bytes and supervisor phases, keeps rollback/failures visible,
and recovers its original request after reload without resubmitting. Explanatory
copy and technical details move under accessible info controls; power actions
retain their separate confirmation. See [Update experience](UPDATE_EXPERIENCE.md)
for research, compatibility and the brief endpoint-reconnection limit. Native
tests/vet and a real Windows browser update passed, including active-work
preservation, reload recovery and a deliberately lost HTTP reply. The installed
desktop package hashes/settings were verified; a fresh native-window visual
check remains open. Host-specific rollout evidence stays outside the repository.

## Console updates with an independent supervisor

The console exposes signed endpoint updates directly from inventory. The
optional supervisor control connection stays separate from command availability;
an explicit Linux recovery action can update a stalled owned endpoint after
checking retained evidence. Manual-only policy leaves installation to the
operator. See [the update contract](AUTOMATIC_UPDATES.md) for bootstrap order,
lost-reply behavior and platform limits. This extends #135 and uses #192's
journal admission repair. Native tests, a real Windows browser update and a
disposable Linux full-journal recovery passed; see the
[acceptance record](CONSOLE_RECOVERY_ACCEPTANCE_2026-11-17.md). A subsequent
installed Windows console request recovered an already-stalled native Linux
endpoint, verified its signed build and reconnection, preserved original request
identities, and completed new commands through Tendril. Updater bootstrap remains
a separate deployment prerequisite; broader fleet/platform acceptance is open.

## Windows desktop management preview

The [desktop management client](DESKTOP_MANAGEMENT.md) packages the existing
dashboard in an ordinary-user Windows app with per-user installation and
Desktop/Start Menu shortcuts. Browser and desktop share a remembered dark/light
theme, the broker API and launcher ownership proof. Installed inventory/history,
theme persistence and owned-companion cleanup were observed. This is an unsigned
preview, separate from the endpoint installer; signing, wider platform coverage
and the unverified lifecycle paths are recorded in the desktop contract.

## Repository scope

Product changes, builds and PRs use portable examples and generic target roles.
Operator infrastructure, deployment-specific monitoring and worker-host setup
remain in external records; they are not product dependencies.

## Installed-agent delivery and standalone CI

[PRODUCT_DELIVERY](PRODUCT_DELIVERY.md) distinguishes conventional endpoint
software from external reasoning harnesses and records wizard/unattended delivery
requirements. Packaging #12 and
receiving-harness acceptance #131
remain open. Current Windows/Linux scripts and Android/Termux helpers are not a
complete setup-wizard or native Android distribution.

The source CI workflow now schedules Windows, Linux and labs on all declared
events, including main pushes, without an external controller. Optional worker
tooling is additive; #194 records
the previous missing automatic coverage and its portability correction.

## Journal admission and observed availability (#192)

**Unreleased follow-up:** acknowledged endpoint receipts no longer have the
fixed 100,000-record / 32 MiB admission ceiling. The on-disk and wire format
is unchanged so request digests and broker replay remain compatible. Active,
unknown and unacknowledged records are still protected. Supervisor recovery
scans journal entries in bounded batches rather than rejecting 10,001 records.
An authenticated independent supervisor can accept a deduplicated update
attempt even when unrelated protected broker history is full; storage failures
and unresolved previous updates still fail closed.
Automatic endpoint logs are truncated on write at 200 MiB, rather than only
being rotated on supervisor restart. This change is not deployed.

**Downgrade warning:** older endpoints still refuse journals beyond their receipt
count or byte ceilings. Never discard receipts to force an older binary to start;
update rollback must preserve a compatible binary and be verified in context.
The unreleased client queue can import a million file entries to disk and run
bounded transfers with stable request IDs. A three-file live transfer and hash
readback passed; a million completed network transfers, background-service
installation and a console queue UI have not been demonstrated. The broker's
job-history bounds, transfer concurrency and 24-hour expiry remain, and
endpoint receipts are still loaded in memory. Physical storage and backpressure
still apply.
The update button selects an already configured, trusted signed feed; publishing
source alone does not publish an artifact or stage a feed. Supervisor, broker and
console replacement through that same button are not yet established.

**Release requirement:** Future supported releases must be discoverable and
applicable through the management update workflow for every applicable component,
including the broker and its independent recovery supervisor. A release is not
ready merely because source or an artifact was published: verify authenticated
distribution, signature and provenance enforcement, version reporting, update
progress, interrupted-update recovery and compatible rollback for each supported
platform. Offline devices must show an honest pending or blocked state until they
can reconnect. Android package installation must respect the device's actual OS
and management permissions; never represent an unverified silent install as a
completed update. This requirement is not implemented in the current release.

The earlier review branch fixed nested runner locking at journal capacity and
compacted fully acknowledged, resolved terminal results into replay receipts.
Full-result limits remain 1,000 / 128 MiB; the earlier 100,000 / 32 MiB endpoint
receipt ceiling is removed by the unreleased follow-up above. Unknown outcomes, active/unacknowledged work and unexpired update
acceptances stay protected. Upgrade the broker before endpoints; receipt support
is negotiated and a retained receipt prevents reconnecting to an older broker.

Device online state now requires completed replay and endpoint traffic within
90 seconds. Queries and disconnect detection cannot refresh `last_seen`.
Source validation passed the full Go suite, `go vet`, dashboard regressions,
an authenticated local stream expiry/reconnect check and a real child invocation
ledger across compaction/reopen. This is not an installed-service rollout or a
proof of power-loss recovery. See issue #192
and the [review](reviews/2026-11-15-journal-admission.md).

Merged source: [1 November reliability completion](INTEGRATION_REVIEW_2026-11-01.md)
combined the outstanding feature stack with main in PR #174 after final-head
hosted Windows/Linux/lab checks. Installed rollout is tracked separately in #153. That record supersedes
older readiness, terminal-idle, CI availability and integration-status snapshots
below; historical platform acceptance remains scoped to its recorded build.

The retention drill uses Python's existing SQLite module rather than requiring
an undeclared SQLite CLI. See [portable CI validation](SELF_HOSTED_CI.md#validation)
for the distinction between source checks and optional worker evidence.

## Runner temporary storage maintenance

#190: The dedicated runner
registration now sets `TMPDIR` and `GOTMPDIR` at service
startup, before `setup-go` runs. The earlier source-entrypoint change covered
compilation and drills but could not protect tool setup from a full OS `/tmp`.
The job-start hook also checks scratch placement, free bytes and inodes on both
OS and work filesystems; see [trusted Linux CI](SELF_HOSTED_CI.md). Roll out only
after draining the selected worker, preserve its registration and unrelated
files, then verify the previously failed source revisions with real CI runs.
Optional control workflows must bound retained results by count, byte and age
and publish their hashes with the exact source revision. Deployment-specific
maintenance and service evidence belong in external operator records.

## Broker history admission

#188, related to #7: normal commands
could fail at exactly 1,000 completed records because the sweep only trimmed
above the cap. Admission now atomically compacts eligible old full results into
bounded durable receipts. Original IDs/outcomes, conflicting-request rejection,
endpoint replay and alias lookups survive; active and unknown work is protected.
The original full-result count and byte limits remain unchanged. See the
[storage and upgrade contract](OPERATIONS.md) and `tendril jobs -capacity`.

Focused Windows package checks cover count/byte pressure, rollback on failed
admission, receipt exhaustion, unresolved evidence, same-ID replay and restart.
Disposable transport rehearsal and installed rollout must be verified separately.

## Standard Android file-transfer enrollment default

Related to #5: new `termux` /
`termux-app` enrollments may omit capabilities to receive the standard shell/files
preset including `transfer`. Explicit restricted lists remain exact. Existing
device IDs require explicit grants, and existing installations are unchanged by
an upgrade. See the [provisioning contract](../scripts/android/README.md#enrollment-capabilities).

The broker, endpoint, client and protocol package checks passed. A disposable
Windows transport fixture used the public-CSR enrollment flow, persisted the
default grants on both sides, downloaded and uploaded a 1,048,593-byte binary
with matching SHA-256 hashes, rejected a restricted enrollment's download, and
downloaded again after restarting the fixture broker/endpoint with the same
identity. This verifies enrollment and transfer integration, not Android OS
storage permissions or deployed-phone operation. No installed grants or services
were changed. Existing-device rollout and physical-phone readback remain separate.

## Android availability companion and wireless recovery

Issue #141 adds a branded native
Android foreground companion, opt-in boot recovery and a fixed Termux helper.
The existing enrollment/UID stays in Termux. Pause and Android force-stop are
respected; a trusted one-use local ticket opens the endpoint dashboard from the
visible app. Uninstall pauses recovery and stops the configured supervisor too.

The controller ADB route can opt into `adb_wireless_serial`: private TLS-service
discovery, an existing ADB pairing-registry entry, hardware serial verification
and transport-ID dispatch replace a changing network selector. No automatic
pairing, debug enabling, legacy TCP fallback or ADB server restart is added.

The signed pilot APK and companion tray were exercised on the emulator: real
RUN_COMMAND permissions/callback, dashboard launch, pause/force-stop, periodic
tray recovery and acknowledged-idle endpoint/supervisor recovery. Paired TLS
reconnected after a changed Android port; emulator NAT required a temporary
loopback forward and address translation in the acceptance harness. Original
enrollment remained online. Real reboot, prolonged Doze, OEM/physical-phone
acceptance, Android 17 trusted-network behaviour and APK updates remain separate.
See [Android persistence](ANDROID_PERSISTENCE.md) for setup and evidence limits.

## Simplified application logo

Issue #139 replaces the detailed
dashboard illustration and outlined small icon with one flat green USB/vine
mark. Dashboard logos, favicons, tray images, Windows executable icons and the
README now share generated contours from `tools/brandassets/main.go`; the
earlier illustration remains available. See the [asset guide](../assets/brand/README.md).
Small-size light/dark previews, desktop and 390 px dashboard rendering, and
icons extracted from the canonical Windows builds were checked. Dashboard
verification substituted only image responses in a read-only browser session;
this asset change has not replaced installed binaries or updated device feeds.

## Device toast notifications

Issue #137 adds a per-device
notification form and the `notify` MCP tool, with fresh session binding, literal
bounded text and retained job recovery. Windows uses the active console user's
tray; Ubuntu requires a graphical session; Android uses Termux:API. There is no
offline queue, click action or automatic retry. Provider acceptance never claims
display or reading. A real SYSTEM-to-user Windows dashboard send and deliberately
lost reply recovered the same job without redispatch. See
[Notifications](NOTIFICATIONS.md) for contracts, requirements and evidence limits.

Signed endpoint release **0.1.5**, source `96765e1`, is installed and hash-verified
on the online Windows, Ubuntu and Android emulator routes. Final-build dashboard
sends reached the Windows provider and Android notification manager; both
recovered lost replies without resend. Installed MCP discovered `notify` and
recovered the original job. Ubuntu has no active user desktop, so visible Linux
delivery remains unverified. Controller/Windows companions were bootstrapped
explicitly; supervisors and the Android status companion remain separate builds.
Hosted Actions are still blocked before execution by account billing.

Updated 31 October 2026. Read this before continuing development or changing an installation.

## Dashboard endpoint updates — #135

The current source adds a per-device typed `agent.update` request through the
existing `exec` grant. Fresh device/route/profile/identity checks precede
dispatch; the endpoint enforces the grant and the supervisor uses the configured signed
feed and trust pin. Offline work is neither queued nor replayed on reconnect.
The terminal job acknowledgement is request acceptance only; final outcomes
(`updated`, `up_to_date`, `failed`, `unknown`) come from the durable supervisor
attempt linked to the job ID and its installed-inventory evidence. Lost replies
are recovered through read-only history, never by resubmission. Windows/Linux
and configured Termux are supported targets; ADB is unsupported. Existing
signature, idle-work/terminal/transfer/journal drain, rollback and reconnect
gates remain. No shutdown/reboot is required. Updater/controller upgrades still
use explicit bootstrap.

Installed browser acceptance completed on Windows, Ubuntu and the Android
emulator: each signed 0.1.2 → 0.1.3 replacement reconnected with clean source
`550c9ee5856eb6ded4d6b8b4dbf0c46cc5252935`, matched the original dashboard attempt,
and passed independent executable-hash and retained-acknowledgement readback.
The controller/dashboard and endpoint supervisors were bootstrapped explicitly.
Physical Android and offline routes were excluded. See the
[acceptance record](DASHBOARD_UPDATE_ACCEPTANCE_2026-10-31.md) for the disposable
lost-reply recovery evidence, lifecycle limits and hosted CI restriction.

## Device details and power controls

Issue #133, stacked on PR #132,
adds clickable device details, read-only OS/resource/network snapshots, recent
route activity and supported power/display actions. Server-side inventory and
identity checks preserve the selected account; short execution windows refuse
delayed power requests. Wake-on-LAN uses explicit MAC/private-local-interface
settings stored in protected dashboard state. Unknown outcomes retain recovery
references and never trigger automatic replay.

An independent review found and reproduced a stale diagnostic poll overwriting a
newer action. The follow-up binds each poll to its captured job/action as well as
the panel generation. A guarded browser regression verifies the newer job remains
tracked and controls remain blocked, using a synthetic action with no dispatch.

Real disposable Windows browser diagnostics, lost-reply recovery and wake-setting
persistence were exercised. A local UDP receiver observed a correctly encoded wake
packet. Read-only Linux and Android emulator collection also ran; Android app
restrictions remain visible. Native power dispatch and ADB support have controlled
coverage, not observed shutdown/reboot/display transitions or hardware wake. No
installed dashboard, endpoint, public listener or physical Android device was changed.
See [the device contract](DASHBOARD.md#device-details-and-actions) and
[reproducible browser acceptance](../scripts/lab/README.md#device-details-browser-acceptance).

## MCP harness integration

Issue #131 extends the MCP adapter
on top of PR #127. Stdio stays the quiet default. Optional Streamable HTTP is
authenticated with a separate token and restricted to literal IPv4 loopback,
with Host/Origin checks. A new export command writes a receiving-agent handover,
process manifest and Codex/OpenClaw/VS Code/generic snippets into a fresh folder,
without copying credentials or modifying harness settings. Both transports share
server instructions, tool annotations and structured error recovery handles.
See [MCP integration](MCP_INTEGRATION.md) for the contract and reproducible drill.

The official Python SDK 2.3.0 completed real disposable native Windows file,
execution and transfer workflows over stdio and HTTP using negotiated protocols
2026-07-28 and 2025-11-25. In-flight client disconnect/reconnect recovered the
same job and a persisted ledger showed a single invocation. Authentication and
foreign-Origin rejection were observed on the real HTTP listener. The Go SDK also
completed a separate live HTTP file round trip; controlled checks cover protocol,
security and recovery. Source integration is not an installed adapter rollout or a new agent turn
inside OpenClaw/VS Code. Receiving-product and other-platform acceptance remain
explicit gates. At the time of that export and disposable drill, no installed
configuration, active MCP process or service was replaced; this historical
statement does not describe the current rollout.

## Diagnostics follow-up

The requested order is published as separate stacked changes: diagnostics #123,
responsiveness #126 and the Files follow-up for #125. The latter adds useful
locations, explicit service/account homes, breadcrumbs, back/forward and tab-local
last-folder memory bound to the exact device/route/profile/account. A restored
path needs an explicit Open path action; failed or stale results cannot advance
history. See [Files navigation](DASHBOARD.md#locations-and-folder-history).
These changes were exercised against a disposable native Windows runtime. They
do not upgrade installed services or establish other-platform lifecycle acceptance.

Issue #124 follows diagnostics with one independent read-only file lane alongside
the ordered command/write lane, captured output snapshots during execution and
accepted/start/finish timestamps. The dashboard distinguishes waiting from running,
shows time limits and follows acknowledged file jobs promptly. Older endpoints or
brokers can lack the new timing fields; the interface states that limitation.
Read the updated [MVP job contract](MVP.md) before rollout.
This changes concurrency: callers needing a post-write read must await that write.

Issue #122 adds a local Diagnostics view, bounded private JSONL records, sanitized
report export and a development mode that expires after 30 minutes or restart.
Read [Diagnostics](DIAGNOSTICS.md) for the capture contract. This is the first
ordered follow-up: publish diagnostics, then improve job responsiveness/progress,
then file navigation. The PR records actual browser/persistence evidence separately
from installed runtime acceptance.

To give Tendril to an agent as a tool, use the separate root [agent integration handover](../handover.md). It covers existing installations, MCP/CLI connection, receiving-harness configuration and a read-only transport check. This document remains the development and deployment history.

For parallel development, read the [contributor/Codex coordination note](AGENT_COORDINATION.md) and the [29 October integration review](INTEGRATION_REVIEW_2026-10-29.md). PR #70 incorporates main through `8a9ff73`, the original commits from #113–118, and the stop-confirmed Android uninstall follow-up. Code and drill snapshot: `ce0b43dbbf46be6bdaba775ed52a3c6111d9ad3e`. Source integration does not change the installed pilot's version.

## Branding and automatic-update follow-up

`feat/branding-auto-updates` follows the dashboard UX branch and addresses #67
and #13. It adds a small vector vine/USB icon, Windows executable resources,
explicit source provenance in executables/presence/dashboard, and a separate
signed endpoint-update supervisor with drain, reconnect and rollback gates.
Read [Automatic updates](AUTOMATIC_UPDATES.md) before activation. The existing
pilot is not assumed to match these sources; compare each running binary's
embedded commit/modified flag and digest. Source integration, a clean build and
an installed upgrade are separate outcomes. The final rollout/evidence is
recorded in the associated PR discussion.

## Dashboard UX follow-up

The `fix/dashboard-folder-navigation` follow-up is based on #120 at
`7df7519ddc6665bc3f4c0bdea0de3c31d669f36d`. It corrects a real Windows junction
being opened as a regular file, makes file inspection useful, and keeps the
path action visible on narrow screens. Read the [folder navigation contract](DASHBOARD.md#folder-navigation-and-windows-links).
The existing broker and endpoint protocol is sufficient; do not relax regular-file
checks or switch identities to bypass the operating system's junction ACL.
The associated PR records the rebuilt browser and installed-runtime evidence.

The controller dashboard UX work is on `feat/dashboard-ux`, based on PR #70 at `125240b5e5f80d6bd6556d78339e19da6fcbc3d5`; review it as a focused follow-up to that integration. It adds searchable device rows, separate task views, a script-first composer, output-first job results and file navigation/editor feedback. [Dashboard](DASHBOARD.md#controller-workspace) describes the workflows and verification boundary.

A first-pass build completed real browser execution, file read/write with independent readback, retained history and cancellation on an isolated Windows endpoint. Desktop and narrow layouts were inspected. Final source checks passed, but the last UI refinements still require a rebuilt-browser check; the operator chose to publish with that check pending after preview restart was blocked. The installed dashboard was not replaced. Continue from the UX branch, complete that bounded acceptance pass, and review before integration.

## Optional dedicated Linux CI

The default source workflow runs Windows, Linux and lab checks for pushes to
every branch, pull requests and manual dispatch. It does not require a separate
control repository or controller. [Optional worker tooling](SELF_HOSTED_CI.md)
can provide additional source/checksum-verified evidence when independently
configured. Its hosts, credentials and operational history remain external.
Hosted scheduling availability and actual passing checks are separate facts.

## Current state

Integration update: CLI and tray launchers share fail-closed ownership proof and destination validation. Native `tendril-tray` supersedes the alternate shell/Python/PowerShell presence paths, and Android notification publication retries transient provider failures. Restored endpoint history has bounded, non-dispatchable reconciliation with durable aliases for never-issued retry IDs; read [Hardening](HARDENING.md) before exercising restore. The integrated source and isolated checks do not upgrade installed pilot services or establish sign-in/reboot acceptance.

The outstanding cleanup, drill assertions and Windows task-ownership corrections are implemented on the integration branch. Native Windows execution and Task Scheduler drills, and native Ubuntu restore, crash/replay, transfer resume, cancellation, security and update drills completed on disposable runtimes. The [integration review](INTEGRATION_REVIEW_2026-10-29.md) maps each PR to its evidence. Hosted Actions jobs for the outstanding branches did not start because of the account payment/spending restriction; local results do not make those checks green. Main merge, installed-service acceptance and release remain separate gates.

The [29 October Android emulator acceptance](ANDROID_ACCEPTANCE_2026-10-29.md) completed the real Termux execution matrix, direct MCP file/execute/readback and bounded screen-off, forced-idle and transport-recovery checks on the recorded pilot artifacts. Reboot did not establish unattended recovery: the endpoint appeared after opening Termux, and the notification companion failed its initial publish and needed a restart. Force-stop required explicit launcher commands after reopening Termux. Those observations are historical pilot evidence, not acceptance of the integrated build. The uninstaller now matches exact endpoint and native companion commands, confirms both have stopped and refuses inspection errors before deletion; native Linux fixture checks passed. Current Android tray builds succeeded for amd64 and arm64, and the amd64 command-line entry point ran in the emulator. Actual Termux notification recovery and uninstall on this build remain unverified; physical Android remains excluded.

The product mark is now a USB-style branching symbol made from green vines. Its transparent master and export notes are in [Brand assets](../assets/brand/README.md). Desktop tray and both dashboard surfaces use matching PNG exports. This asset change does not alter agent execution, startup or authentication; installed binaries need a normal GUI-build update to adopt it. Android's local dashboard is branded, while the compact notification retains the Termux add-on's small icon.

Desktop tray and Android emulator notification work is tracked in #67. Read [Presence](PRESENCE.md) for the user/session boundary and installation. Before upgrading the broker, read [Hardening](HARDENING.md): old device records require operator-selected public certificate pinning; restore now creates a fresh broker ID. Source-level recovery fixes must not be confused with an installed broker upgrade.

PR #70 contains the presence implementation, recovery corrections and outstanding PR integration described above. On earlier pilot builds, the controller user confirmed the Windows tray/dashboard workflow, the Windows endpoint had a separate signed-in-user tray, and the Android emulator notification opened its protected status page. Ubuntu's endpoint, native D-Bus menu and headless local dashboard were exercised; a visible user desktop was unavailable. These observations do not establish sign-in/reboot acceptance of the integrated build. Android changes are restricted to the emulator until deployment acceptance. At the time of those pilot observations, the pilot broker had not been upgraded; optional transfer/session dashboard panels could be unavailable on that older broker while core devices/jobs remained usable. This is historical context, not current rollout status.

Launchers now verify a fresh HMAC ownership proof before sending the protected key to a local listener. Each launch includes an independent public query nonce to load current assets even when an existing tab holds older JavaScript; the authorization ticket stays in the fragment. Both browser surfaces also consume new launch fragments safely. Keep the launcher, tray and embedded dashboard assets together when updating.

Recurring console flashes were subsequently located on the Windows controller. Its ADB availability polling started console clients without Windows suppression. The installed bridge now suppresses child consoles and starts directly from its scheduled task as a GUI-subsystem executable. A 45-second observation of the active desktop captured five actual ADB child starts with no visible console window. The earlier endpoint-host cleanup did not resolve this separate controller defect. Use `scripts/build-windows.ps1` for all Windows background binaries; interactive task and tray installers reject console-subsystem builds. See [Verification](VERIFICATION.md) for the bounded observation and remaining startup-cycle limits.

**The MVP is implemented and has completed real Windows, Ubuntu and Android workflows.** It is merged into `main` through PR #17. MVP delivery #16 and native build/protocol issues #2/#3 are closed with evidence. The earlier native-probe PR #19 was closed as superseded; its code did not land. PR #20 aligned documentation with the merge. GitHub remains authoritative for current branch and issue status.

[MVP](MVP.md) defines the implemented contract. [Verification](VERIFICATION.md) records observed outcomes and limits. [Operations](OPERATIONS.md) gives portable installation, service, update and recovery guidance. Architecture and roadmap documents also contain planned capabilities beyond the MVP.

The localhost dashboard is implemented under #18. A manually started Windows process was verified listening only on loopback. The browser displayed real routes/history, completed an Ubuntu command, created and read back a Unicode file on a physical Android endpoint with matching digest, and observed a cancelled Ubuntu process group. Anonymous API access and foreign Host/Origin requests were rejected; the launcher-key DACL was verified. The Windows endpoint was offline during this dashboard check, so its browser execution path remains unverified. The scheduled-task installer with a protected launcher key and startup recovery is implemented, and the access boundary (loopback-only, Host/Origin, session cookie, CSRF, launch-ticket rules) was re-drilled script-first on the dev host; installation on a live sign-in/reboot host and broader browser testing remain pending. Documentation uses generic target roles and portable examples; historical commits have not been rewritten.

Dashboard integration PR #23 includes the merged work from #21/#22 and consolidates it into one protected `tendril-dashboard` entry point. The canonical `GET /v1/jobs` response is the paginated envelope documented in [Dashboard](DASHBOARD.md), including captured-byte counts. The original bare-array API and `tendril-dash` entry point are superseded; update dashboard and broker together when adopting this API. Upstream authorship is retained in the merge history. Browser history was also confirmed after reload. The installed runtime predates the final byte-count metadata integration; its existing envelope is compatible with the verified dashboard.

## Verified deployment roles

| Component | Observed execution context |
| --- | --- |
| Windows controller broker | Native `TendrilHost` service as LocalService, with protected local SQLite state |
| Controller client | Native CLI and local stdio MCP under an operator account; a native agent invocation directly discovered enrolled routes |
| Ubuntu endpoint | Native systemd service as root |
| Windows endpoint | Native `TendrilEndpoint` service as `NT AUTHORITY\SYSTEM` |
| Android phone | Genuine Android ARM64 executable under the Termux application UID, with private keys and journal |
| Android ADB route | Separately paired Android shell route, associated with the phone's logical device through a nonce check; one endpoint process observed under its pairing account's task |
| Android emulator | Genuine Android amd64 endpoint used for connection and endpoint-crash recovery checks |

The broker's device listener was restricted to a private interface and subnet. The authenticated client API was loopback-only. Endpoints initiated their connections, and no public DNS/proxy/tunnel/NAT route was introduced. Native Windows operation required no WSL or Hyper-V dependency.

Builds used Go 1.27.3 and pinned module dependencies. Android used NDK r30/API 24 with cgo for the native resolver. A crossbuild alone does not establish native runtime support.

## Observed workflows

Real stdio MCP write, execute and persisted readback completed on Windows, Ubuntu and the physical Android phone. A cross-device workflow created synthetic output on Windows, processed it on Ubuntu, saved the report on Android and displayed its expected content in a phone viewer. The visible result was inspected independently of command acceptance.

Closing MCP and restarting the broker during an Ubuntu job preserved the original job. A new client recovered completion, identical resubmission returned the same ID, and the invocation ledger showed one start and one completion. Emulator transport interruption likewise recovered one invocation.

The final phone build executed and read the report with its screen off and keyguard locked. Temporary screen timeout and provider settings were restored. A Termux shell with a `sleep` child was cancelled; independent inspection found both processes absent. This checks that managed process group, not deliberately detached work.

An emulator endpoint was killed during a running job and restarted with its journal intact. The job became `outcome_unknown`, with exactly one invocation in the target ledger. Its bounded child finished naturally; no process reattachment or continued supervision after the crash was claimed. Such a record counts as attention, not as an outstanding cancellation: `counts.cancelling` and `state=cancelling` cover only cancellations on record for work that has not settled, and the record's `termination` statement is what says the endpoint went away rather than stopped the process.

Windows and Ubuntu deadline checks observed stopped child heartbeats. Output overflow was drained with explicit truncation. Create-only conflict preserved the existing file. Anonymous API access, an ungranted profile and a device stream without a client certificate were rejected. Temporary Android bootstrap transport and consumed enrollment authorizations were removed.

## Availability and recovery limits

Phone screen-off operation was observed while USB-powered with a Termux wake lock. Deep Doze, unplugged idle, Wi-Fi changes, physical-phone force-stop recovery and reboot recovery remain unverified. The tested phone blocked Termux:Boot through Play Protect; that decision was respected. The emulator accepted the add-on, but installation is not proof of reboot recovery.

The phone installation currently needs Termux opened and its documented launcher run after restart or force-stop. ADB task logon-trigger behaviour has not been verified through a sign-out/sign-in cycle. ADB cancellation remains distinct: stopping its controller-side client cannot establish remote Android termination, so interrupted dispatched work reports `outcome_unknown`.

## Continue development

Complete dashboard #18 against the real installed workflows, then continue the remaining reliability, lifecycle and recovery scope in #7, #8, #11 and #12. Read each issue's actual acceptance criteria before declaring completion.

Interactive terminals are implemented end-to-end for Unix: capability-gated endpoint PTYs, a broker relay (64 live sessions, 30-minute idle timeout, output shedding for stalled pollers) and `tendril terminal` with raw-mode attach and Ctrl-] detach; closing a stream terminates the managed session shell and its process group or Windows Job Object (deliberate detachment and externally launched services remain outside the guarantee) and clients learn within one poll; `tendril session-close -id` ends another client's session from the operator side. Windows endpoints run real ConPTY sessions (spawn, output streaming and exit verified on the Windows CI runners); the interactive input leg now passes the Windows CI runner (typed after prompt draw — input written before the child has an input reader is swallowed by ConPTY, and the client buffers early keystrokes for up to three seconds to match); the live Windows-host drill remains. A Windows user-session companion is scaffolded (an endpoint on a second `user` route of the same logical device, started by a per-account at-logon scheduled task); the live logon drill is unverified. Device certificates renew in flight: endpoints ask over their own mTLS stream inside the last 30 days of a 90-day certificate, the broker reissues from the verified peer identity with a live revocation check, and `tendril devices` shows each certificate expiry (`cert_not_after`); an already-expired identity must re-enroll. Broker backup/restore preserves the CA and journal, rebases restored paths and uses a fresh broker installation ID with an explicit endpoint authority switch; scheduled snapshots and cross-host restore discipline remain operational procedures. Signed-update verification (Ed25519-signed release manifests with expiry and version policy) is implemented and enforced by the update helpers before a service is stopped; the helpers additionally watch for broker re-registration after the swap and roll back to their own previous binary when a candidate never re-registers (verified on a real systemd unit inside a container; the Windows variant of that check awaits an installed-service rehearsal). Automatic application scheduling remains unimplemented. Expected-hash compare-and-swap replacement, broker-mediated resumable uploads and downloads up to 4 GiB with mid-transfer resume, MCP transfer tools, an MCP live-session view (`session_status`: appearing and vanishing entries *are* the lifecycle, nothing is replayed), and broker-side terminal job/ticket retention are now implemented; a transfer progress channel (newest-first transfer list with live offsets) and endpoint replay-journal cleanup (terminal, broker-acknowledged records past a retention window) are now implemented. Blocked kernel/network filesystem calls do not have a hard latency guarantee. Do not delete journals to free capacity or resubmit an ambiguous mutation with a new request ID.

Broker startup now binds both the private device listener and loopback client API
before reporting SCM Running. Address-not-available retries stay on the configured
private address for at most 20 seconds. Invalid settings, permission errors and
occupied ports fail with their actual reason. The service retains timestamped
errors in a rotating 64 KiB log plus one backup; operator-requested stop is clean.
Controller install/update helpers enable and read back reported-failure recovery,
while preserving existing action delays. Native verification is recorded with the
integration result; this does not claim a reboot was performed.

Terminal closure is a request until the endpoint confirms process cleanup. Pending
closes remain visible as `closing`, hold their slot, reject input and retry if the
stream queue is busy. A periodic worker requests idle closure using
`session_idle_seconds` (default 1,800). Completed sessions retain the close reason
and queued output until drained, or for another idle interval after completion.
Linux PTY cleanup includes shell, foreground and background job-control groups in
the same OS session; deliberately detached sessions remain outside containment.
`GET /v1/sessions/capacity` and `tendril sessions -capacity` expose held and
awaiting-drain counts. An attached CLI names device loss on stderr and preserves
stdout bytes already received.

Retained job history supports device/route/state, caller request ID and inclusive
whole-second `since`/`until` created-time bounds. Settled captured byte content can
be exported to owner-only files with `tendril job -result-dir <dir>`. Transfer
history supports device/route/direction/state filters and paging, with unfiltered
`counts` alongside each page. Broker-side deduplication and endpoint journal
replay are independent: a matching request can execute again only after neither
store retains usable deduplication evidence. Never delete live journals to make
room or retry an ambiguous mutation with a new request ID.

Consult deployment-specific operator instructions before host work. Inspect active jobs before stopping a service, preserve enrolled identities and protected state, and verify the affected real workflow after an update. Keep personal names, host inventories, private domains, local operator paths and raw operational evidence outside the repository. Record meaningful product outcomes and limitations in the issue, [development log](DEVELOPMENT_LOG.md) and verification record.
