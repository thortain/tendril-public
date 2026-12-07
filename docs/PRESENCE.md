# Tray and Android notification

Remote one-off messages are available through dashboard **Send notification**
and MCP `notify`; they are separate from the ongoing status notification. See
[Device notifications](NOTIFICATIONS.md) for platform/session requirements and
the distinction between provider acceptance and visible display.

Tracked by #67. `tendril-tray` runs in the signed-in account, separately from the broker or endpoint service. Closing its menu application does not stop an agent, cancel jobs, revoke a device or delete journals.

Windows and Ubuntu desktops get a Tendril icon with **Open dashboard**, **Refresh status**, **Start at sign-in** and **Quit tray**. The status line distinguishes the controller's online routes from an endpoint's local connection state. Both primary and secondary clicks open the Windows menu. Windows may initially place the icon in its hidden-icons area. Ubuntu needs a desktop session with a StatusNotifier/AppIndicator host; a server login or GDM greeter is not a user's tray.

The application mark is a flat green USB trident with a single leaf, shared by
the tray, browser and Windows executable resources. Its generated PNG/ICO sizes
and source contours are documented in the [asset guide](../assets/brand/README.md).
Artwork changes appear in installed components only after their binaries are
rebuilt and replaced; regenerating repository images alone does not update a
running tray. Android's Termux-owned small status glyph remains separate.

Android has an ongoing Tendril notification with an **Open dashboard** action. It uses the matching Termux:API add-on and the `termux-api` command package. The add-on must have the same signing source as the existing Termux installation, and Android must allow its notifications. Installing a notification does not defeat Android's background restrictions or establish reboot/force-stop recovery. Physical-device deployment remains separate from emulator acceptance.

The current Termux:API notification can auto-cancel when its body is tapped, despite the ongoing flag. The companion republishes its status every 30 seconds, so the notification may briefly disappear; the endpoint continues running. In the emulator, the explicit **Open dashboard** button preserved the notification. This is a limitation of the current companion, not an uninterrupted notification-lifecycle guarantee.

If tapping the notification works only while Termux is in the foreground, allow **Display over other apps** (also called **Draw over other apps**) for **Termux** in Android's app settings. This normal per-app permission enables the background-to-browser launch on affected Android versions; it was required for the emulator's home-screen notification acceptance. Do not disable Android's global background-activity policy. The upstream [Termux setup documentation](https://github.com/termux/termux-app/wiki/RUN_COMMAND-Intent#draw-over-apps-permission-optional) explains this permission and Android's background-activity restrictions.

## Dashboard and privilege boundaries

The controller command uses its existing protected client configuration and opens the full dashboard:

```text
tendril-tray -config <absolute-client-config> -state-dir <private-dashboard-directory>
```

An endpoint companion has no broker operator credential and does not read endpoint private keys, journals or command output. It shows a local, read-only status dashboard:

```text
tendril-tray -status-file <absolute-presence-file> -state-dir <private-dashboard-directory>
```

Both modes listen only on `127.0.0.1:9460`. They reuse the dashboard's protected launcher key, one-use launch tickets, browser sessions, Host/Origin validation and CSRF rules. Before sending the launcher key, the opener requires a fresh nonce/HMAC proof that the listener already owns it. The launch URL is never logged. An existing dashboard must implement that proof handshake; update an older separately installed dashboard before reusing it. `-open -state-dir <directory>` opens the running dashboard without starting a second tray. No remote dashboard URL, WAN listener or firewall exception is created. On older controller brokers, missing transfer/session APIs are explicitly shown as unavailable while devices, jobs and supported tools remain usable.

Each launch includes a fresh, non-authorizing `?launch=` query nonce so an already open browser tab loads the current page after an upgrade. The separate authorization code stays only in the `#connect=` fragment and is removed before browser requests. The public query nonce cannot establish a session. Clients accept only the expected loopback destination and this single canonical query parameter; proof-capable older servers with no query remain compatible. Current pages also consume fresh fragment tickets without creating another polling loop.

On endpoints, set optional `presence_file` in the endpoint configuration to an absolute path in a **separate operator-owned directory**. The service must be able to write it; the intended desktop account needs only read access. Do not relax the permissions of the endpoint's secret/state directory. The snapshot contains route, permission profile, build version, connection state, refresh time and active-job count. It excludes hostnames, device IDs, paths, credentials and job contents. The directory must not be writable by a less privileged account. A missing snapshot reports unavailable; one older than 35 seconds reports **Not reporting**, even if its last state was connected. Snapshot failure does not stop agent work.

The tray is an interface, not a second endpoint or an elevation mechanism. A separately enrolled Windows `user` route remains optional and independent. The local endpoint page cannot run commands or control the machine service. Use the controller for authorized remote work.

## Installation and startup

`tendril-tray` is the supported presence implementation on all three platforms. The older `tray-windows.ps1`, `presence-ubuntu.py` and `presence-termux.sh` experiments are superseded; their new-install entry points are disabled or labelled retired. They remain in source for reviewing existing installations and removing legacy startup entries. Do not enable both implementations. Explicitly remove the matching old startup entry before installing native presence; no installer silently removes another process or task.

The shared CLI launcher and native companion now use the same strict ownership proof and destination checks. HTTP 404/405 is a refusal, not permission to send a key. Windows browser opening uses the shell API directly without a console helper.

The Android companion retries a failed notification publication after 2 seconds, doubling up to the regular 30-second refresh interval. A successful publication resets the delay. It logs availability transitions, keeps its dashboard running during provider failures and responds to cancellation during the wait. This improves transient Termux:API startup handling; it does not grant notification permission, start Termux after force-stop, or establish reboot recovery.

Build the Windows binary with the [canonical Windows helper](../scripts/build-windows.ps1): `.\scripts\build-windows.ps1 -Command tendril-tray`. It selects the GUI subsystem so starting the tray does not allocate a console window. Run `scripts/lab/install-tray.ps1` as the intended desktop account, selecting either `-ClientConfig` or `-StatusFile`; `-Start` starts it hidden in that session. The installer rejects console-subsystem binaries, verifies a private account-owned runtime, copies the binary, checks its digest, registers current-user sign-in startup and creates a Start-menu shortcut. It never runs the icon as the service's SYSTEM/Session 0 identity. Quit the installed tray before upgrading its binary.

Ubuntu builds can use `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`. `scripts/lab/install-tray.sh <binary> <status-file>` installs the binary and application/autostart entry for the account running the script. Run it as the intended desktop user. Launch Tendril from Applications or sign in. A headless status-server check can use `-headless`, but that is not evidence that a graphical tray icon appeared.

For Android, `scripts/android/build-android.ps1` accepts `-Command tendril-tray` in addition to `tendril-endpoint`, retaining the NDK/PIE/native-resolver requirements. Inside Termux, `scripts/android/install-presence.sh <binary>` requires `jq`, installs a `start-tendril-tray` launcher and adds `presence_file` while preserving a private config backup. Restart the matching endpoint build after active work finishes, then start the companion alongside `start-tendril`. The optional second argument `boot` creates the companion's Boot entry only when the existing endpoint Boot entry is present; it refuses an unexpected existing companion entry. The installer does not install Boot, restart active jobs or bypass OS prompts. Keep output in private Termux files.

The desktop **Start at sign-in** checkbox writes only the current account's startup entry. It refuses to replace an unrelated Tendril entry. **Quit tray** closes the companion and its owned dashboard, while an independently running dashboard and the machine services retain their own lifetimes. Only one companion can own a given dashboard state directory.

## Verification limits

The integrated companion retries transient notification-provider failures with bounded backoff from two to thirty seconds; cancellation interrupts the wait. This keeps the companion and local dashboard alive while a provider is unavailable. Helper checks verify retry and cancellation, and the Android amd64 binary starts in the emulator. Actual Termux provider recovery for this build is still unverified; see the [integration review](INTEGRATION_REVIEW_2026-10-29.md). These checks do not establish reboot or force-stop recovery.

The [29 October emulator run](ANDROID_ACCEPTANCE_2026-10-29.md) verified the actual notification/dashboard action but did not establish unattended reboot startup. The companion exited after an initial Termux:API notification error and recovered when restarted separately. Force-stop required explicit relaunch after reopening Termux. Keep these lifecycle gaps separate from successful interactive notification use.

Source checks cover endpoint dashboard owner authorization, rejected command APIs, foreign Host rejection and stale status handling. Native builds support Windows, Ubuntu and Android; cross-compilation alone is not runtime evidence. Record installed-process identity, actual menu/notification action, browser rendering, loopback listeners and startup readback separately. A sign-in entry is not proof of a subsequent sign-in/reboot cycle. The current pilot outcomes are recorded in [Verification](VERIFICATION.md).
