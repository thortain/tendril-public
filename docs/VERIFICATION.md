# Verification and acceptance evidence

Status: working MVP verified on real Windows, Ubuntu and Android, 28 October 2026. The sanitized evidence below distinguishes completed observations from the broader unfulfilled acceptance matrix. A build or unit check alone does not satisfy a live workflow gate.

The localhost dashboard in #18 was exercised in a real browser against the installed broker using a manually started Windows process. Device/history display, an Ubuntu command with retained output, physical Android Unicode file create/readback with matching SHA-256, and Ubuntu cancellation with observed process-group termination succeeded. The listener was only `127.0.0.1:9460`; anonymous API access returned 401, foreign Host/Origin requests returned 403, and the launcher key had a protected account/SYSTEM/Administrators ACL. Windows endpoint execution was not re-run because that endpoint was offline. Scheduled-task installation and logon/reboot recovery remain unverified. The older results below concern CLI/MCP and retain their original scope.

## Android emulator acceptance — 29 October 2026

The [detailed emulator record](ANDROID_ACCEPTANCE_2026-10-29.md) adds actual Termux execution/error/byte/deadline checks, direct MCP write/execute/readback, short forced-idle operation and one interrupted-job recovery with an independent single-invocation ledger. The notification action reached the authenticated dashboard. Reboot did not establish unattended startup; the companion failed its initial notification publish, and force-stop required explicit manual relaunch. Configuration, certificate, binary and file integrity were preserved, and the installation was left online. Exact pilot hashes and modified-build markers are recorded; this is not acceptance of the current main or final integration tree. Physical-phone lifecycle gates remain open.

## Receiving-agent integration — 28 October 2026

Related work: #6 and the portable [agent handover](../handover.md).

The active Codex session used its registered Tendril MCP tools to discover the live fleet and submit three bounded, read-only identity commands. Windows returned SYSTEM, Ubuntu returned root and the Android emulator returned its Termux app UID. Each durable job reached `succeeded` with exit code zero. These were actual native agent tool calls through the installed adapter and broker, not configuration readback or a mocked transport. No physical-phone command or endpoint file mutation was part of this check.

The portable Python connection checker also completed a real stdio lifecycle against the installed adapter: initialize, initialized notification, tool discovery and `devices`, followed by clean process exit. It reported the original eight tools and aggregate inventory without printing device identifiers, names or credentials. This proves MCP and broker connectivity; it does not prove an endpoint operation by itself. Current source defines twelve tools, so integration must use discovered schemas and installed broker support.

The installed OpenClaw 2026.10.4 CLI exposes native MCP management commands. The [OpenClaw guide](OPENCLAW_INTEGRATION.md) covers native registration and a conditional controller-node route, but no OpenClaw agent call, paired-node Tendril connection or custom-harness agent turn was verified. No Gateway configuration or running service was changed. The strict write/execute/independent-readback acceptance in LOOP-01 remains separate from these read-only probes.

## Tray and notification pilot — 28 October 2026

This is the bounded evidence for #67 and PR #70. It supplements the earlier dashboard/MVP observations rather than retroactively extending them.

| User path or boundary | Observed result and limit |
| --- | --- |
| Windows controller tray | Installed in the signed-in account with HKCU startup and a Start-menu shortcut. The user confirmed the tray and dashboard work. Dashboard devices/jobs were served from the existing broker; missing optional transfer/session APIs no longer block those core views. |
| Windows endpoint separation | GUI-subsystem tray runs in the selected user session, while the endpoint service remains SYSTEM. Authenticated local status returned Connected; anonymous access was rejected. No service credentials were copied into the user runtime. Removing its completed temporary setup task did not establish that the controller was free of console flashes; the later controller observation below supersedes that broader inference. |
| Windows controller background polling | ADB availability polling lacked Windows child-window suppression. The bridge was replaced with a GUI-subsystem build and its existing task migrated from a PowerShell wrapper to the executable directly, preserving identity and journal. From 20:03:05 to 20:03:50 UTC, a diagnostic observer verified access to the active session's WinSta0/Default desktop and observed five actual ADB child starts without a visible console or Cascadia window. It exited afterward. The original windows were not captured before stopping the old bridge, so attribution rests on the unsuppressed launch path; the post-fix observation is bounded to that interval. |
| Ubuntu presence | Updated root endpoint reconnected and executed a real MCP request. Per-user binary and autostart entry were installed; isolated native D-Bus registration/menu Refresh/Quit and authenticated headless dashboard worked. No actual user graphical session was available, so visible icon, browser click and next-login startup remain unverified. Temporary verification processes were stopped. |
| Android emulator notification | Genuine Android x86_64 tray and endpoint run under Termux with the matching notification add-on. Android's log exposed a blocked background browser launch even when the command returned success. After enabling Termux's standard Display over other apps setting, actual home-screen tap, repeat launch with Chrome open and the explicit Open dashboard button after a tray-only restart showed Connected. The endpoint PID stayed unchanged. Chrome opened new tabs; same-tab handling has separate script-regression evidence. Body taps auto-cancelled the notification until the next 30-second publication tick; the explicit button preserved it. Physical devices were not modified. |
| Launcher ownership | A fresh HMAC nonce proof is required before the Go/PowerShell launcher sends its protected key. A real impersonating listener fixture was rejected without receiving the key; valid dashboard reuse and Windows PowerShell execution succeeded. Browser requests cannot use the proof endpoint. |
| Private local surface | Pilot dashboards bind only 127.0.0.1:9460. Anonymous local-status access returned 401; authenticated access succeeded; foreign Host/Origin requests were rejected. Android access through the emulator network address was refused. Protected key/state permissions were read back. No public network route was added. |
| Recovery/security source changes | Meaningful native process, filesystem, SQLite, mTLS and protocol regressions plus native CI support the corrections in [Hardening](HARDENING.md). The pilot broker remains the earlier build pending explicit certificate migration; these are not live broker-upgrade claims. |

Boot/autostart configuration readback is not reboot or sign-in evidence. The tray does not broaden endpoint permissions or supply interactive-desktop execution through a SYSTEM service. The earlier Android lifecycle limits below still apply.

Windows process probes additionally exercised ADB/native commands and ConPTY with actual child processes. Ordinary command children had no console HWND; startup requests hid a real GUI probe window, and ConPTY output remained available without a visible window. The canonical package builder emits GUI-subsystem host, endpoint, MCP, dashboard and tray binaries, while deliberate command-line clients keep console output. Installer checks accepted actual GUI builds and rejected console/truncated binaries. These checks support the controller observation; startup flags are not a sandbox against an arbitrary application deliberately opening its own later window. The explicit Open dashboard action intentionally opens the browser.

An isolated installer fixture in actual Termux verified config preservation and private backup, explicit Boot opt-in, repeat installation of a matching Boot entry, and refusal to replace a differing entry. The Windows and Ubuntu CI run for code commit `e326d6f` completed its native checks, build and browser lifecycle harness. This supports the source changes; it does not extend the live workflow claims above.

## MVP integration evidence — 28 October 2026

The installed broker runs natively on the controller as LocalService. The Windows endpoint runs natively as SYSTEM; the Ubuntu 24.04 endpoint runs as root under systemd. The physical Android phone runs a genuine Android ARM64 endpoint under its Termux application UID, with a separate ADB shell route. An Android amd64 emulator supplies additional recovery evidence. Builds use Go 1.27.3; Android uses NDK r30/API 24 and cgo. Dependencies are pinned in `go.mod`/`go.sum`.

| Observation | Evidence and limit |
| --- | --- |
| Real endpoint loop | MCP write → native execution → persisted file readback completed on all three real platforms. Android UTF-8 content and SHA-256 matched; Windows literal Unicode and shell-special argv survived native execution. |
| Cross-device task | Windows produced JSON, Ubuntu processed it to a verified result, and Termux saved the transferred report into the phone's Downloads folder. ADB selected the viewer and an inspected screenshot showed the actual Tendril report and expected result. |
| Native Codex integration | A separate ephemeral Codex invocation called `mcp__tendril__devices` directly and saw all real routes plus the emulator. The integration is registered as local stdio MCP; no remote LLM was added. |
| Broker/MCP restart | Closed the MCP client and restarted the installed broker during a running Ubuntu job. A new client recovered success under the same job ID. Repeating the identical request returned that job, and the target ledger contained exactly one invocation and completion. |
| Android reconnect | Interrupted only the emulator's dedicated private connection during a running job. Reconnect recovered the original result; duplicate submission returned the same job and the target ledger showed one execution. |
| Android endpoint crash | Sent SIGKILL to the emulator endpoint during a running job. Restart recovered the original job as `outcome_unknown`; its invocation ledger still contained exactly one invocation. The bounded surviving child was allowed to finish naturally. This establishes conservative reconciliation without replay, not process reattachment or continued deadline supervision. |
| Physical-phone locked operation | On the final phone build, a Termux execution and persisted report read succeeded with the screen off and phone locked. The original screen timeout was restored. This is a bounded screen-off observation, not deep-Doze or unplugged-idle evidence. |
| Physical-phone cancellation | Cancelled a real Termux shell with a `sleep` child. The job reported managed-group termination, and independent target inspection found both the parent and child absent. Detached sessions and the separate ADB route remain outside this guarantee. |
| Deadlines and descendants | Real Windows and Ubuntu jobs spawned children writing heartbeats. Deadlines reported observed termination, and two later target file reads showed the child heartbeat had stopped. Scope is Windows Job Objects / POSIX process groups, not escaped or external-service descendants. |
| Output and files | An oversized Ubuntu stdout stream completed with explicit truncation and a bounded MCP preview. Create-only write refused an existing result file; subsequent readback retained the original hash. |
| Authentication/private boundary | Anonymous HTTPS API access, an ungranted profile and a gRPC execution stream without a device certificate were rejected. The broker binds only the selected private IPv4 interface; the client API binds only loopback. Exact-program firewall scope is the authorized private subnet. The Ubuntu endpoint reached the broker but could not reach the client API through the controller's private LAN address. No WAN route/proxy/NAT change was made; an external WAN probe was not run. |
| Android route binding | A fresh nonce written through the phone's Termux route was read byte-for-byte through the selected USB ADB target before registering the second route under the same logical device. Both report their own observed UID. |
| Final deployment and cleanup | Final broker, Ubuntu endpoint and Windows endpoint builds were deployed; the physical-phone final build was used for the locked-operation and cancellation checks. The ADB scheduled task owned by the pairing account was Running with one endpoint process. Temporary Android bootstrap facilities were removed. A configured task and boot add-on do not establish tested logon/reboot recovery. |

The first Windows script invocation correctly returned the native execution-policy failure. The fixture then used an explicit process-local PowerShell execution-policy flag; no persistent policy was changed. An Android activity launch initially succeeded while its viewer showed access denied; that was treated as a failed visible result, corrected through Termux's granted content URI, and visually checked. Android shell transport is unsuitable for assuming lossless binary screenshot output; the successful capture used device-side base64 and local decoding.

Raw operational evidence, exact device IDs, certificates, job payloads and screenshots are retained only in protected local storage. They are not repository artifacts. See [Operations](OPERATIONS.md) for the running services and operating procedures. Deep Doze, unplugged idle, Wi-Fi-change recovery, physical-phone force-stop recovery and reboot recovery remain unverified. The physical phone currently requires Termux opened and its documented launcher run after restart or force-stop; the blocked Termux:Boot installation was not bypassed. The current MVP also does not establish endpoint-crash process reattachment, signed updates, certificate rotation, disaster restore, interactive terminals or large-file transfer.

GitHub issues own current work status and acceptance criteria. This document describes the evidence required for the [roadmap](ROADMAP.md) and [platform contract](PLATFORMS.md). Record observed outcomes and limits in the linked issue and development log, then update handover information.

## Evidence rules

- Exercise the actual agent-facing interface and deployed execution identity. A CLI/protocol probe is useful supporting evidence, but the first working loop also needs a real MCP call from the controller's existing agent.
- Use approved test devices, synthetic files and bounded processes. A request to develop Tendril is not authorization to reboot production machines, revoke their existing keys or disrupt active work.
- Inspect persisted target state independently of the operation's success response. For visual Android work, inspect the visible result; do not infer success from ADB accepting a command.
- Record exact OS/architecture, compiler and dependency versions, build commit, installation mode and execution profile. Keep private identifiers, credentials, live command output and personal content out of Git and issues.
- Focus automated coverage on protocol invariants and plausible regressions. Report meaningful failures and remaining uncertainty, not test totals.
- Mark skipped, blocked and simulated checks explicitly. Missing evidence is not a pass. A release claim cannot be broader than the devices, operating modes and failures actually exercised.

## Stage acceptance matrix

The table is the broader acceptance plan. Only the bounded observations above are established; related rows may be partially exercised without satisfying every subcase. Stage labels describe the implementation sequence, not a claim that all stages passed.

| ID | Stage | Scenario and required observation |
| --- | --- | --- |
| ENV-01 | S1: native spike | Run the native build on Windows, Ubuntu and Android/Termux. Record actual identity, shell discovery, working directory, file access and private-state permissions. Validate compiler target and persistence dependency on each. |
| ENV-02 | S1: native spike | Run the Windows probe as the intended service identity; inspect an authorized UNC destination and show that interactive mapped-drive access is not assumed. Verify the controller's service/adapter ADB ownership without copying private keys into artifacts. |
| LOOP-01 | S2: first real tool loop | Through MCP from the controller, select each device explicitly, write a synthetic script/file, execute it with its native interpreter, read output and independently read back its persisted result. Confirm reported account, route and working directory match reality. |
| EXEC-01 | S2: first real tool loop | Send equivalent native scripts containing quotes, dollar signs, backticks, backslashes, Unicode and multiline content. Compare transmitted payload hashes and persisted results. Capture stdout/stderr, nonzero exit and decoding metadata correctly; no universal shell syntax is assumed. |
| AUTH-01 | S2: first real tool loop | Submit a wrong/ambiguous device, unauthorized execution profile and denied capability. Observe explicit rejection with no execution. Put instruction-like text in remote output and confirm it grants no authority. |
| SEC-01 | S2 and each deployment change | Inspect actual listener addresses and firewall scope; verify access from permitted and unpermitted locations where authorized. Check for unintended public proxy/tunnel/NAT exposure and keep the client API/ADB server local. A bind check alone is not complete network-boundary evidence. |
| SEC-02 | S2 and before release | Use synthetic secret markers in protected input/output, enrollment and errors. Inspect metadata logs, command lines, issue evidence and artifacts for unintended retention. Verify retention permissions, rotation/revocation and removal of expired enrollment grants. |
| JOB-01 | S3: durability | Disconnect transport during a running job, reconnect and recover its original job ID, output sequence and final state. A target-side invocation ledger must show one execution. Duplicate same-payload submissions return the original job; changed payload with the same ID is rejected. |
| JOB-02 | S3: durability | Restart the broker while a bounded job runs. Recover journal/output state and verify the target-side effect without command replay. Also close the MCP client and retrieve the result after reopening it. |
| JOB-03 | S3: durability | Crash the endpoint/worker at defined boundaries: before spawn, after a synthetic append but before completion is durably reported, and after completion. Reconcile evidence honestly. An ambiguous side effect produces `outcome_unknown`; reconnect must not append again automatically. |
| JOB-04 | S3: durability | Cancel and time out a job with known child processes. Observe termination of the managed group on each supported platform. Return partial/unknown cancellation when termination cannot be established; a cancellation request is not proof. |
| JOB-05 | S3: durability | Fill bounded output/storage and concurrency limits using synthetic data. Confirm clear backpressure/truncation and retained-output state without unbounded memory/disk growth. Retrieve output through bounded MCP pages without omissions or silent cursor resets. |
| JOB-06 | S3: durability | Target an offline device: default execution is refused/deferred explicitly, never silently queued. An explicitly queued request runs only within its grant and expiry; an expired request never executes after reconnect. |
| FILE-01 | S4: working environment | Read a file, modify it independently, then submit a patch against the previous hash. Observe conflict and preserve the newer contents. Exercise paths with spaces/Unicode and permission errors under the actual service or Termux identity. |
| FILE-02 | S4: working environment | Transfer a synthetic 2 GB file through the broker, interrupt and resume it, then compare source/destination hashes and sizes. Record the exact byte count, paths and route, quota behaviour, partial-file cleanup and atomic finalization. Prove both directions on supported routes; phone storage constraints must be explicit. |
| TERM-01 | S4: working environment | Open a real supported terminal, send input, resize, stream output and close it. Observe terminal/process state on the endpoint. A disconnected terminal is not claimed recoverable until reconnection behaviour is demonstrated. |
| WIN-01 | S4: working environment | Use the signed-in-session helper with explicit session selection. Verify user identity and authorized file access, then log out or remove the session. Observe an accurate unavailable result without fallback to SYSTEM or another user. |
| AND-01 | S4: working environment | Bind Termux and paired ADB to one authorized phone. Disconnect each route independently and verify separate capability/status reporting. Attempt ambiguous/wrong-device binding and permission denial; no silent route/identity switch occurs. |
| AND-02 | S4: working environment | Measure Termux behaviour with screen off, unplugged idle/Doze, Wi-Fi change, reboot and force-stop. Record time windows, settings changed, observed availability and recovery actions; restore temporary settings. Test installed startup behaviour after the required Termux:Boot setup. |
| AND-03 | S4: working environment | On a designated test phone, revoke ADB authorization or disable debugging and observe an actionable ADB failure while Termux remains independently represented. Re-pair through the visible authorized flow and verify the intended phone before acting. |
| AND-04 | S4: working environment | Use ADB to open a synthetic result placed in an authorized phone folder. Confirm the visible content on the intended phone. Command acceptance or process exit alone is insufficient. |
| PKG-01 | S5: install and recovery | Install/uninstall each platform package in the designated environment, reboot where authorized and verify service/startup identity, connection, state permissions and cleanup. Preserve user data and keys according to the documented uninstall choice. |
| UPDATE-01 | S5: install and recovery | Reject tampered/untrusted payloads and disallowed versions. Interrupt update installation and deploy a signed candidate that fails to start/reconnect. Observe independent recovery to a working version, stable device identity and preserved job records; do not rely on the broken candidate to repair itself. |
| RESTORE-01 | S5: install and recovery | Restore broker state and required protected material into an isolated private test instance. Verify registry/jobs, key handling and reconnection without duplicate execution or two brokers concurrently commanding the same enrolled endpoints. |
| FLOW-01 | S6: lab rollout | In one agent conversation, create/run a Windows script, process its synthetic output on Ubuntu, transfer the result into a granted Android folder and use the verified ADB route to open it. Inspect each persisted result and the phone display, then repeat the relevant interrupted step without duplicate execution. |

## Running recovery scenarios

Use a disposable workspace and synthetic invocation ledger for crash/retry scenarios. Identify the side effect separately from the completion record so the scenario can detect duplicate execution. A mock broker or injected transport error can support development, but release evidence must include the real process and durable storage boundaries.

Record whether a process continued, was terminated or could not be located after each failure. An endpoint restart and a broker restart are different scenarios. Host reboot may terminate work; the accepted result is correct reconciliation and no automatic replay, not invented process survival.

Large-file checks must use sufficient disk capacity and explicit quotas. Record the exact size convention for "2 GB"; select a payload above 2 GiB as well if validating signed 32-bit offset boundaries. Do not load file contents into the model context or retain large fixtures in Git.

Network/private-boundary checks must state the vantage point. If an authorized outside-network check is unavailable, report that part unverified and retain configuration/listener evidence separately. Do not expose a listener publicly to make the check easier.

## Compact evidence template

Copy this into the linked issue or a sanitized verification record. Retain only the evidence needed to assess the claim.

```text
Issue / acceptance IDs:
Date and time (with timezone):
Build commit / package hash:
Platform versions / execution profile / route (sanitized):
Scenario and authorized test scope:
Expected behaviour:
Observed operation result:
Independent persisted or visible outcome:
Failure/recovery steps and resulting state:
Evidence locations (no secrets or live personal data):
Outcome: observed working | failed | partial | blocked | simulated only
Unverified limits / follow-up issue:
Cleanup and restored settings:
```

Mark an issue complete only when its required observations exist or its scope has been explicitly changed with the remaining work tracked. Record failures without replacing them with unrelated passing checks.
