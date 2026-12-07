# PR integration review — 29 October 2026

> Historical record: earlier issue numbers refer to prior development and are not links to a current public tracker.

Code and drill snapshot: `ce0b43dbbf46be6bdaba775ed52a3c6111d9ad3e` on PR #70. The subsequent handover update changes documentation only. This is a source integration and disposable-runtime verification record. It does not record an installed pilot upgrade, a main merge or a release.

## Incorporated work

Base main: `8a9ff73de81726090d3d957e3d2dab2d842f3bd8`. Original PR #70 head: `24943be42e94d896e98fb45dd36990ab54d645e6`. Contributor commits were merged without rewriting their history or pushing their branches.

| Input | Preserved head | Integrated result |
| --- | --- | --- |
| #113, offline queue | `2edb571d8df33e350d0635255ae7231b0166b6f7` | Exact device/route offline evidence, first-submit result and HTTP rejection checks; durable queued work, expiry no-op and admission precedence observed. |
| #114, Android uninstall | `ff3e5b096f654de18af3559d4976d4efe9f29fdc` | Exact endpoint and native companion selection; confirm both stopped before removal; refuse missing/erroring inspectors. |
| #115, upload resume | `2b260ee9eb3cbc66d0291923fde25b37877717f0` | Endpoint staged offset drives upload resume. The drill accepts a legitimate zero persisted cursor before the first flush and still requires byte-exact upload/download completion. |
| #116, admission quota | `cbe38b3c2961974e98284fe6182dee18c96aac45` | Memory boundary asserted immediately after the intended pending-job projection; no extra seed rows hide an increased limit. |
| #117, terminal sessions | `ffe41e429a048f5dc31aa8e90c9d79a628c76d44` | Structured poll/list/close checks, required offline precondition and recorded child-PID cleanup; inspector errors and output containing `404` cannot satisfy control-state assertions. |
| #118, session capacity | `5b61b9a53bf91ebeee84fdf3c4f4aceef518ccb6` | Broker-wide capacity, endpoint-confirmed closure and poll-drain release tested; the fixture must actually acknowledge close. |
| Stop-confirmed uninstall follow-up | `9ff88f988667f577a566474ca911f7e83ed9160b` | Preserved alongside #114; extended to the native companion and fail-closed inspection/termination behavior. |

Additional integration commits correct shared launcher proof, bounded restored-journal reconciliation, endpoint health state, Android notification retry, exact Windows task ownership and lab cleanup/assertions. Native presence is the supported tray/notification path; alternate shell/Python/PowerShell presence installers are superseded.

## Observed Windows behavior

- The native Go suite and vet completed on `c3d7122`, including actual ConPTY lifecycle, hidden-startup and process-containment regressions. Embedded dashboard reconnect scripts completed their focused JavaScript checks. `ce0b43d` changes only two Bash drill files after that run.
- Canonical GUI-subsystem background packages built, and packaging/version-output checks completed. This verifies the executable format and local process behavior; it does not repeat the historical pilot desktop observation on every installed endpoint.
- `execution-semantics-drill.ps1` ran against its own native broker/endpoint. It observed literal arguments, raw output bytes, native permission denial, output truncation and real Job Object deadline termination. Recorded parent/child process identities were absent and the child's heartbeat stopped; a missing completion marker alone cannot pass.
- `task-ownership-drill.ps1` used real Task Scheduler with a disposable GUI fixture in a path containing spaces and an apostrophe. Exact WQL found only the intended configuration. The owned task stopped and unregistered; a task using the same binary with a different config was refused and remained running. Disposable tasks were cleaned up. Legacy wrapper variants have contract checks, not a real logon rehearsal.
- `update-release-chain-drill.ps1` exercised signature/expiry/trust/version/hash rejection and a clean guarded swap with a retained backup. Expected rejections required a failing exit and the intended token. The temporary server exited. This did not replace or restart an installed service.

## Observed Ubuntu behavior

Native Go tests, vet and command builds completed on the integrated production code. Verification started from `555174c`, with the corrected scripts copied before their respective runs. A source-input comparison against `ce0b43d` confirmed the Go/module inputs and executed drill logic; embedded dashboard text differed only in line endings, and the final transfer-script difference was a comment. The added observation-helper tests were also run separately. Private logs and scratch data are retained outside version control.

- Hygiene exercised successful and forced-failure cleanup. Unrelated matching sentinel processes and a pre-existing sentinel file survived; owned children exited.
- Offline queue and terminal drills completed against real broker/endpoint subprocesses. Terminal arithmetic executed, geometry changed, recorded PTY children ended and a lost session did not resume after reconnect.
- Restore fencing used distinct original/restored broker IDs. The endpoint refused the new authority, accepted an explicit selection, persisted it and reconnected after the override was removed. Post-snapshot retained history recovered the original job identity without another invocation.
- Identity lifecycle repeated explicit authority selection, active revocation and re-enrollment under the same logical device ID. An in-flight job stayed `outcome_unknown` rather than being silently executed again. Certificate expiry and two simultaneously running restored authorities were not exercised by this drill.
- Crash boundaries observed accepted-before-launch failure with zero invocations; a mid-run crash with an unknown outcome; and a durable terminal record not yet acknowledged by the broker, replayed with retained output and one invocation. Invariant failures are fatal rather than retryable timing misses.
- Cancellation observed a real grandchild running before the request and absent afterward, a stopped completion path, and cancellation before launch with zero side effects. Deliberately detached processes remain outside POSIX process-group guarantees.
- Security/file checks required exact protocol responses, consumed-token absence, persisted file bytes and hashes, and unchanged bytes after an expected-hash conflict. Interrupted upload, broker restart and upload/download resumption completed with identical bytes.
- Signed-release, live swap and rollback drills preserved identity/history across disposable process restarts and refused invalid candidates. MCP stdio and dashboard API drills exercised their actual transports. API evidence is not browser rendering, and fetching a completed job from a second MCP process is not a new in-flight client-disconnect proof.
- Android uninstall fixtures ran as native Linux processes: exact endpoint and companion matches stopped, same-binary/config-path/data-argument decoys survived, and stubborn processes or failed/missing inspectors prevented deletion. This verifies selector and script logic on Linux, not Termux uninstall acceptance.

Focused negative controls reject malformed/erroring device/list/process observations. Raising the admission budget to 130 MiB in an uncommitted build overlay made the corrected memory-boundary regression fail as intended; the production limit was not changed.

All broker/device listeners used the selected private interface and a single-host source range; operator APIs stayed on loopback. No firewall, reverse-proxy, tunnel or public route was created.

## Android build and remaining provider check

Current native tray builds completed with Go 1.27.3 and Android NDK r30/API 24:

| Target | SHA-256 | Evidence |
| --- | --- | --- |
| Android amd64 | `12d4b5e23ece1cc3f8e1b168b10c87af99b12252ae6ae44e76ebf6f6542a9aea` | Hash read back from the emulator; binary loaded and printed its command-line help under Android shell. |
| Android arm64 | `7feb315ee10b9a9f947c2dda5766bf3482d4f93cfca9038eba73d6c47f04bc26` | Cross-build only; no physical-device execution. |

The emulator's cold boot did not expose the earlier Termux app installation, so that pilot could not be treated as a current ready endpoint. Termux and its matching API app were installed on the emulator, but no new Tendril identity was enrolled. Local execution policy blocked the combined temporary localhost-server/Termux setup step before it ran. It was not retried through another route. Actual notification-provider failure/recovery, dashboard notification action and uninstall on this integrated Termux build remain unverified. The Android shell help check does not establish any of those behaviors.

Earlier real Termux execution, screen-off/idle, transport and notification observations remain in [Android acceptance](ANDROID_ACCEPTANCE_2026-10-29.md), pinned to their recorded pilot artifacts. Reboot/force-stop gaps recorded there remain open. No physical Android device was operated during this integration pass.

## Review and release gates

Hosted Actions jobs for the outstanding PRs had no executed steps and reported an account payment/spending restriction. That is a runner-start blocker, not evidence that all regression tests ran and failed. Historical successful runs do not validate this combined SHA. Restore hosted execution and inspect the resulting checks before treating the PR as merge-ready.

The integration is ready for source review, with these acceptance limits still open: current-build Termux provider and uninstall behavior; visible Ubuntu desktop and sign-in startup; installed Windows task/logon/reboot and service-update rollback; installed cross-platform MCP workflow checks on the selected release build; and OpenClaw/custom-harness operation beyond setup documentation. Do not close those issues from these isolated checks. Main merge and a versioned private release are separate operator decisions.
