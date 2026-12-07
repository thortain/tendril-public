# Android emulator acceptance — 29 October 2026

Related acceptance: execution #5, Android lifecycle #11, packaging #12, presence #67, and integration PR #70.

The installed emulator completed the Termux execution matrix, direct MCP file/execute/readback, a bounded forced-idle check and one transport-interruption recovery. Reboot did **not** establish unattended startup: the endpoint appeared after manually opening Termux, while the companion failed its initial notification call and needed a separate restart. Force-stop required explicit launcher commands after reopening Termux. The installation was restored and verified afterward. These findings keep the lifecycle/release gates open.

## Version and scope

Observed on 29 October 2026, approximately 01:44–02:05 UTC: Android 16/API 36, x86_64 emulator, Termux 0.118.3, Termux:Boot 0.8.1, Termux:API APK 0.53.0 and command package 0.60.0. Execution used the existing `termux` route, `termux-app` profile and actual application UID; it did not use root or silently substitute ADB execution. ADB controlled only the explicitly selected emulator's lifecycle/UI and its existing private forwarding. Physical devices were excluded.

The installed artifacts were retained throughout:

| Artifact | SHA256 | Embedded build information |
| --- | --- | --- |
| Android endpoint | `4ed18a49a8e87cf2095cf7081f375dd8649bcecf42b0a77c6d93554ccce3d088` | Go 1.27.3, Android amd64, cgo, PIE; revision `20fc3dda9ca72f404e1c58e106d3965826f79a79`, modified working tree |
| Android native companion | `a197e0d8a47c7562df6a70a058c1eca2195322dcf814d7cf635b0f26a76d3a82` | Go 1.27.3, Android amd64, cgo, PIE; revision `f8242b55ae6fef33b89cd3e6b3c9f9e9197e7274`, modified working tree |

These are exact pilot-artifact results, **not acceptance of current main `5d3fc00` or the final integrated PR #70 tree**. The modified-build markers prevent attributing either binary to a clean commit alone. No endpoint, companion or broker binary was upgraded. The installed companion is PR #70's native path; these observations do not validate the alternate shell notification implementation from #73.

## Execution and receiving-agent evidence

The active agent used its registered Tendril MCP tools to create a UTF-8 file, execute an independent checksum/read command, then retrieve the persisted file. Returned content and digest agreed byte for byte. The wider binary-output matrix used the installed CLI through the same broker and route, retaining protocol byte fields rather than assuming text decoding.

| Case | Observed result |
| --- | --- |
| Literal argv, cwd and persistence | A separate argument containing Unicode, quotes, dollar signs, backticks, a pipe, ampersand, tab, backslash and newline reached a file unchanged. Independent `files.read`, endpoint SHA256 and the requested working directory agreed. |
| Nonzero exit | `exit 7` returned `failed`, exit code 7 and exact `bad-news` stderr. |
| Unavailable interpreter | A nonexistent executable returned `failed` and the native not-found error. |
| Permission denial | Reading a newly created mode-000 file failed with actual permission denial under the application UID. Its mode was restored afterward. |
| Binary output | Bytes `fffe6f6b00656e64`, including non-UTF8 and NUL, returned exactly with `encoding: raw-bytes`. |
| Bounded output | A 600 KiB producer completed with exactly 262144 captured bytes and `truncated: true`. |
| Deadline and descendant | A requested 1500 ms deadline returned `timed_out`. A separate observation found the child's nonzero heartbeat unchanged over two seconds and neither recorded parent nor child running. The check permits zombie state; it does not prove every PID was reaped or cover descendants that deliberately escape the managed process group. |

The existing main-side shell drill was not run unchanged on this installed device. Its local disposable-broker assumptions, `/bin/sh` and `/bin/cat` paths and broad process cleanup do not establish Termux portability. The equivalent cases above used the actual Termux binaries and an owned fixture directory without stopping unrelated endpoints.

## Lifecycle and visible presence

| Scenario | Observed result and limit |
| --- | --- |
| Notification action | The delivered Tendril notification displayed Connected. Its actual **Open dashboard** button opened the authenticated local Connected page in Chrome before the lifecycle tests and again after manual recovery. The shade needed a separate collapse to inspect the page. |
| Screen off | Android reported `mWakefulness=Asleep`; a new Termux execution and persisted checksum completed. |
| Forced deep idle | After simulated unplug and `force-idle deep`, Android reported `IDLE` before and after a bounded execution/check interval. Execution and file checksum completed. This short forced-idle emulator result is not natural unplugged Doze or a physical-phone battery/network result. Idle was unforced and simulated battery state reset. |
| Transport interruption | Removed only the emulator's existing reverse rule and reset that emulator's ADB transport to close established forwarding. The route became unavailable; a new file request during recovery returned `DEVICE_OFFLINE`. Restoring the original private rule recovered the original in-flight job. Same-request resubmission returned its original job ID, and an independent ledger contained exactly one start and one completion. Initial four-second recovery allowance was insufficient; this was not instantaneous recovery. |
| Reboot | A changed kernel boot ID confirmed a real emulator reboot. Android itself exceeded the harness's initial 90-second boot allowance, so observation continued without another reboot. After Android finished booting, user state was `RUNNING_UNLOCKED`; no endpoint/companion appeared during a further bounded startup observation. Restoring the ADB reverse rule alone did not recover the route. |
| After opening Termux following reboot | The endpoint subsequently connected without manually entering its launcher command. This timing does not establish why Boot delivery was delayed. The companion logged `Tendril notification unavailable; check Termux:API and Android notification permission` and was absent. A separate companion restart succeeded. No claim of unattended reboot recovery is made. |
| Force-stop | Android force-stop removed the Termux endpoint and companion processes; the route became offline and stayed offline during the observation. Reopening Termux alone left it offline. Explicit existing endpoint and companion launchers restored both. This verifies the documented manual recovery boundary, not force-stop survival. |
| Final preservation | Configuration and endpoint certificate hashes, installed binary hashes and synthetic file content matched their pre-test values. The original completed job remained retrievable; resubmission retained its ID and the ledger still contained one invocation. Private config, endpoint key and launcher key remained mode 0600. |
| Final local boundary | Local health returned HTTP 200; anonymous local-status returned HTTP 401. A request to the emulator's non-loopback address failed to connect (curl exit 7, HTTP 000); the probe did not retain the precise socket error. Existing forwarding was restored; no new public route/listener was introduced. |

Termux was not battery-optimization-exempt in the baseline. Its background-policy prompt during recovery was denied to preserve that policy. The standard background browser-launch permission from the earlier pilot was retained. No global background restriction was disabled. The emulator was left online with endpoint and companion running, idle state ACTIVE and the authenticated local dashboard visible.

## Follow-up and gates that remain open

- Diagnose Boot/startup delivery under the recorded Android policy, then repeat a real reboot without opening Termux to make it pass. Configuration readback is insufficient.
- The native Android notification loop exits on an initial publish failure and on a later publish error. The observed startup failure makes bounded retry/readiness handling a concrete C1 follow-up; the underlying Termux:API failure cause is not yet established.
- Do not execute `scripts/android/uninstall-termux.sh` against the installed emulator even with a different `HOME`: its `pkill -f 'tendril-endpoint -config'` can select the actual same-UID endpoint across directories. An owned-process fix is needed before genuine uninstall/state-retention acceptance. This is a source finding, not a destructive live reproduction.
- Re-run relevant cases against a clean integrated artifact. Complete the physical-phone wrong-device/revocation/re-pair, natural Doze, Wi-Fi handover and deployment gates only when that scope is authorized. The emulator observations do not close them.

Raw job records, request IDs, device identifiers, environment paths, logs and screenshots remain in private operational evidence. This document contains only the portable results and artifact identity needed for review.
