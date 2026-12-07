# Tendril backlog

> Historical record: earlier issue numbers refer to prior development and are not links to a current public tracker.

GitHub issues are authoritative for current status. This index retains the staged sequence and dependencies. The all-platform MVP is implemented; [MVP](MVP.md) and [Verification](VERIFICATION.md) distinguish completed scope from the broader release plan.

Management onboarding: #204
tracks the [GitHub setup instruction](../SETUP.md), discovery from an installed
endpoint, separate native management authorization, console/MCP installation and
receiving-harness verification. Compatible release and live rollout remain
separate gates; see [Management bootstrap](MANAGEMENT_BOOTSTRAP.md).

The [installed-agent delivery contract](PRODUCT_DELIVERY.md) requires a Windows
`.exe` wizard, simple Linux package and Android APK, with unattended deployment
through the same engines. This delivery is incomplete: #12
tracks packaging and #131 tracks
receiving-harness acceptance. #194
removes the default source CI dependency on an external controller.

Endpoint journal/availability review: #192
tracks bounded admission, retained replay receipts and freshness-based online
status. Source regression evidence is separate from installed rollout.

Android availability follow-up: #141
adds the native recovery companion and explicitly paired wireless ADB discovery.
[Setup/evidence](ANDROID_PERSISTENCE.md) records emulator recovery and TLS
reconnection; reboot, prolonged Doze and physical-device acceptance stay open.

Harness portability follow-up: #131
extends #6 with generated handovers/configuration snippets, optional authenticated
loopback MCP HTTP and independent-client acceptance. Receiving-product agent turns
and installed rollout remain separate from the disposable SDK evidence.

**MVP delivery:** #16 is closed and published through PR #17. Most remaining open-issue work is **live acceptance on installed hosts** — the Android lifecycle pass (#11), uninstall and service-level update rehearsals (#12, #13), Windows service identity and firewall scope (#4), the restore/re-enroll drills on pilot hosts (#14), the Windows signed-in-session and terminal work (#10), tray/notification sign-in behavior (#67), and the dashboard browser pass plus pilot (#18, #15). The reconciliation, cancellation, security-boundary, dashboard-API, identity-lifecycle, execution-semantics and signed-update rehearsals that used to be live-only now run as CI drills on every push (eighteen bash drills plus a PowerShell PosixSmoke lane; see [scripts/lab/README](../scripts/lab/README.md)) — they cover the protocol and lifecycle contracts on synthetic lab hosts, not the installed-service or desktop-GUI acceptance acts above. GitHub status stays authoritative.

| Issue | Milestone | Depends on | Outcome |
| --- | --- | --- | --- |
| #1 | Foundation | None | Establish the Tendril project and tracked planning baseline |
| #2 | S1 | #1 | S1: Prove native Windows Ubuntu and Termux builds |
| #3 | S1 | #1, #2 | S1: Implement the versioned protocol and execution contract |
| #4 | S2 | #2, #3 | S2: Build the private Windows controller broker and enrollment |
| #5 | S2 | #2, #3 | S2: Build native execution and file adapters on all platforms |
| #6 | S2 | #4, #5 | S2: Connect the existing controller-side agent through MCP and CLI |
| #7 | S3 | #6 | S3: Implement durable job reconciliation and output replay |
| #8 | S3 | #7 | S3: Enforce cancellation deadlines quotas and offline queue rules |
| #9 | S4 | #6, #7, #8 | S4: Implement conflict-aware file edits and resumable transfers |
| #10 | S4 | #6, #7, #8 | S4: Add interactive terminals and explicit Windows user sessions |
| #11 | S4 | #2, #6, #7 | S4: Bind paired ADB and verify the Android lifecycle |
| #12 | S5 | #8, #9, #10, #11 | S5: Package native installation startup and uninstall |
| #13 | S5 | #12 | S5: Implement signed updates with independent recovery |
| #14 | S5 | #7, #12 | S5: Prove broker restore and device identity lifecycle |
| #15 | S6 | #9, #10, #11, #12, #13, #14 | S6: Complete the cross-device pilot and first private release |
| #18 | — | MVP (#17) | Add a localhost dashboard for devices, jobs and remote tools |
| #133 | — | #18 | Clickable device details, live diagnostics and supported power/Wake-on-LAN actions |
| #135 | — | #18, #13 | Per-device dashboard request for a configured signed endpoint update, with durable outcome recovery |
| #67 | — | MVP (#17), #18 | Add desktop tray and Android notification with local dashboard launch |

Follow-up outside the S1-S6 ladder: #18 depends on the merged MVP (#17). Three findings sit outside the S1-S6 ladder, all with GitHub as the authority on what is still open.
#154 - **closed**, delivered by #174
(merge `b2cb27b`). A terminal's final status and reason are retained independently of the bounded output queue, a
poll drains earlier output across the 128-frame page boundary before the entry is reported closed and removed, and
capacity or idle cleanup can no longer discard a still-live session. The wider surfacing questions raised in that
thread - beyond stderr, listing or draining closed entries - were not part of its acceptance and are not scheduled.
#153 - **closed**, delivered by the same merge. Startup failure
reasons land in bounded, rotating protected diagnostics beside the operator config; the service refuses to report
Running until **both** the device and loopback client listeners are bound, publishing service-control progress
checkpoints while it waits; a private interface that appears late is retried only for address-not-available on the
configured address, never with a wildcard or public fallback; a partial bind is released rather than reported as
ready; and reported-failure recovery is enabled and read back by the install and update path. A disposable
service-control registration exercises the real service code, so readiness and restart policy are observed by tests
rather than assumed - see `internal/broker/startup_test.go` and `internal/broker/listen.go`.
#166 - **open**. An intermittent lab-drill port collision. Fixed
so far: the derived port that was never probed is gone, a bind failure is reported as a bind failure, and drill port
allocations are named in CI logs. Still open: the probe-then-close race itself. The recommendation on the issue is to
reserve rather than probe - disjoint deterministic port ranges per drill - which is a change to a helper all
eighteen drills use, so it waits for the owner's call.
The dashboard now also carries live terminal-session visibility and certificate-expiry display, a protected scheduled-task installer with launcher-key startup recovery, and a scriptable boundary drill recorded in operations docs; browser rendering against pilot endpoints (including the Windows endpoint) remains the acceptance gate.

## Diagnostics and everyday dashboard use

- #122: Private bounded diagnostics, sanitized reports and timed development capture; see [Diagnostics](DIAGNOSTICS.md).
- #124: Concurrent read-only file work, retained execution snapshots and truthful queue/run timing. Installed platform acceptance remains separate from isolated Windows evidence.
- #125: Files locations, breadcrumbs and successful-folder history scoped to the selected device account; browser-tab memory never automatically dispatches jobs.
- #135: Per-device signed endpoint update request and durable attempt status; installed browser replacement/reconnection verified on Windows, Ubuntu and an Android emulator. See the [acceptance record](DASHBOARD_UPDATE_ACCEPTANCE_2026-10-31.md) and [update contract](AUTOMATIC_UPDATES.md#dashboard-request-contract--135). PR integration remains separate.

## Desktop presence

#137: Dashboard/MCP device
notifications with current-session binding and retained outcome recovery. See
[Notifications](NOTIFICATIONS.md).

#67: Windows/Ubuntu tray, Android ongoing notification and protected local dashboard launch. Source and pilot outcomes are tracked separately; full sign-in/reboot and physical-phone rollout remain acceptance work.

#139: Simplify and unify the
USB/vine application logo across dashboard, favicon, tray and executable assets.
See the [asset guide](../assets/brand/README.md); source/rendering/package checks
are separate from installed rollout.

## Receiving-agent integration

#6: [Portable handover](../handover.md), MCP connection check and Codex/OpenClaw/custom-harness setup. Direct Codex discovery and identity execution are observed; a receiving OpenClaw agent and a remote controller-node bridge still require their own acceptance evidence.

## Milestones

- S1 Native contracts and build spike: Prove native Windows, Ubuntu and Termux builds and freeze the initial execution/file contracts before selecting dependencies.
- S2 First real agent loop: From the existing controller-side agent, complete a real native execution and file round trip on all three platforms through MCP.
- S3 Dependable jobs: Recover original job state/output after interruption; reconcile uncertain effects; observe cancellation and bounded resource behaviour.
- S4 Working sessions and Android depth: Complete interactive/file workflows, Windows user context and paired Android ADB operations with actual target verification.
- S5 Install and recover: Verify package startup, signed update failure recovery, protected identity lifecycle and broker restore.
- S6 Lab pilot and first release: Complete the cross-device workflow from one agent conversation and publish an evidence-bounded private release.

## Progress discipline

The foundation issue closes after the documents are committed, the remote branch is verified and repository visibility is confirmed. Implementation issues stay open until their actual acceptance evidence is recorded. A project setup commit is not completion of S1.

Update issue status at meaningful boundaries and keep the handover current. Use the verification evidence template when closing implementation work. Do not count tests or documents as a substitute for the milestone outcome.
