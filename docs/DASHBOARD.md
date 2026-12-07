# Local dashboard

The same controller interface is available in the Windows
[Tendril Management desktop preview](DESKTOP_MANAGEMENT.md). Browser and desktop
default to dark mode; the appearance button remembers a light/dark preference
without storing credentials or job content. The existing protected launcher and
session requirements apply to both.

Updated endpoints keep a read-only file lane available during long commands.
The job view distinguishes waiting/start deadlines from execution/time limits,
shows intermediate captured output and exposes recorded timestamps. Missing
timings on older installations are labeled explicitly. Files follow acknowledged
jobs promptly without retrying submissions; command details refresh every three
seconds. See the [MVP contract](MVP.md) for concurrency and output bounds.

The **Diagnostics** workspace records bounded private companion observations and
offers a sanitized report. Development mode adds timings and browser error
categories for 30 minutes. See [Diagnostics](DIAGNOSTICS.md) for the capture and
retention contract; endpoint-native logs remain separate.

Status: the controller UX has been reworked around devices, commands, files and job history under issue #18, with diagnostics (#122), responsiveness (#124) and Files navigation (#125) follow-ups. Rebuilt companions completed actual browser workflows against a disposable Windows broker and endpoint. Installed startup, other-platform acceptance and a release remain separate; the earlier baseline evidence is retained below.

The dashboard is a separate local client of Tendril's existing broker. Use the
**Tendril Dashboard** desktop shortcut on the controller to sign in. It uses the same protected operator client
configuration as the CLI and MCP adapter; the operator credential stays in
the server process and is never sent to the browser.

The shortcut exchanges a protected dashboard-specific launcher key for a
single-use browser link that expires after 60 seconds. The browser consumes
the link's fragment code and removes it from its history. An authenticated
browser can reopen <http://127.0.0.1:9460/> during its operator session.
The companion enforces one hour idle and 24 hours from authentication. Foreground
operator input renews the idle deadline. Polls, tab reloads and reconnects do
not extend either deadline. **Sign out** revokes the browser session immediately.
After expiry, the standalone launcher-authenticated browser needs a fresh launch.
Do not copy
launcher keys or sign-in links into notes, chat, logs or browser storage.
Restarting the dashboard replaces its launcher key and ends its existing browser
sessions; use the shortcut again to sign in.

A programmatic shortcut exists for launchers that are not a desktop icon:
`tendril dashboard-launch -state <dashboard state directory> -port <port>`
performs the same handshake — it reads the launcher key, exchanges it for a
one-use ticket over loopback, hands the URL to the platform opener (Windows
ShellExecute, Linux `xdg-open`, Termux `termux-open-url` when detected, macOS
`open`) and prints the result; `-open=false` returns the URL without opening
anything. Treat the printed URL like a credential: single use, 60 seconds.
Tray menus and persistent notifications should call this command rather than
reimplement the launch handshake.

### Named operators with SSO

Start a separate controller dashboard with `-operator-oidc <absolute-config.json>`
to require your identity provider on every sign-in. Register a public OIDC
client with authorization code, S256 PKCE and the exact redirect URI
`http://127.0.0.1:<port>/auth/callback`. Use its literal loopback address to open
the page. Give this instance its own port and protected state directory. The
listener stays private to the host. Protect the integrity of the configuration
with the same filesystem permissions as the broker client configuration.

```json
{
  "issuer": "https://idp.example.invalid/tenant",
  "client_id": "registered-console-client",
  "mfa_acr": "provider-defined-mfa-context",
  "operators": { "immutable-provider-subject": "Operations" }
}
```

Use the exact tenant issuer and an authentication context the provider issues
only after MFA. Tendril requires a fresh signed authentication time, matching
MFA context and an allowlisted subject. Discovery, signing keys and token
exchange use HTTPS. The browser receives an HttpOnly, host-only, SameSite
Strict session cookie. The short-lived callback binding is SameSite Lax.
Reauthentication rotates the session. The local launcher cannot authorize a
browser on this listener. Provider tokens stay server-side and are discarded
after verification.

The displayed name comes from the allowlist. Operators share the grants of
this dashboard's broker client configuration. Local diagnostics attribute
mutations to a pseudonymous issuer/subject reference under the existing
bounded retention policy. The broker still records its configured client
identity. **Sign out** ends the Tendril session on this console.

The timeout defaults follow the [NIST reauthentication guidance](https://pages.nist.gov/800-63-4/sp800-63b/aal/).

Devices show their actual execution identities and separately available
routes. Select the intended device and route before submitting a command or
file operation. Termux and ADB retain their different permissions. Recent jobs
and results come from the broker and remain available after a page reload.
Closing the page or stopping the dashboard does not cancel an accepted job.
Read its existing result before submitting new work after a connection failure.
An `outcome_unknown` result is uncertainty, not permission to retry a mutation.

## Controller workspace

- **Devices** is the starting view. Search by device name, platform, account or route, or filter availability. Online routes appear first. Click a device name or **Details** for its diagnostics and supported actions. Command and Files remain direct shortcuts; unavailable actions remain disabled. Android Termux and ADB remain distinct routes even when they belong to one device.
- **Run command** starts with a command/script editor using the selected platform's explicit interpreter. Execution settings reveal the interpreter path, timeout and working directory. Literal executable/argument mode remains available without shell parsing. The submitted route and profile are unchanged; selecting another device never silently substitutes its permissions.
- **Job history** has device, route and state filters plus broker-backed pagination. The result drawer puts status, output and exit code first. Execution details reveal the actual identity, termination scope, timestamps, IDs and exact submitted arguments. Copy text copies the displayed UTF-8 preview; Save bytes preserves the original payload. Unknown outcomes and cancellation requests retain their distinct explanations.
- **Files** has a device selector, path bar, locations, breadcrumbs, back/forward and clickable directory entries. Writes use a separate text editor and default to create-only. Changing the selected route or account clears the previous result. Accepted file actions bring the result into view; accepted writes close the editor while preserving its draft. Only last-folder locations and their identity keys are saved in tab-local storage; content, commands and credentials are not.
- **Live activity** contains transfer/session status and terminal close controls. These panels no longer occupy unrelated views. Unavailable broker features remain distinguishable from an empty list.

The compact device summary links to online routes, active jobs, successful results or the complete job history. The Needs attention count includes failed, cancelled, timed-out, expired and unknown outcomes; use the history state selector to inspect a specific outcome. The existing broker API has no combined attention-state filter.

The controller uses the existing vine mark, a dark green navigation rail, lighter work surfaces, visible keyboard focus and a single-column layout on narrow screens. The endpoint-only status dashboard remains a separate surface.

### Device details and actions

Issue #133 adds a route-specific
panel with connectivity/last seen, platform/version, expandable execution identity,
source/certificate/capability details and recent retained jobs. Opening it reads
inventory and history; it does not submit a command. Metadata refreshes while the
panel is visible. An unavailable refresh leaves a labeled stale snapshot and
disables actions. Missing build/version fields from older agents stay unreported.

**Collect diagnostics** submits one bounded read-only `exec` job using fixed
platform scripts: Windows CIM/PowerShell, Linux `/bin/sh`, or Android system shell
in the selected Termux/ADB account. It reports OS/uptime, CPU/memory, storage,
network and execution identity. Results are timestamped snapshots, not a continuous
health monitor. Missing tools, permission denials and truncated output remain
visible; a successful collection is not a claim that every counter was accessible
or the device is healthy. A changed identity clears the panel's previous snapshot.
These private observations can include hostnames, addresses and account names.
They remain in the normal retained job result, not the sanitized companion report.
Closing the panel does not cancel an accepted diagnostic job.

Supported actions use the existing `exec` capability and exact device/route/profile.
The server fetches fresh inventory and verifies the form's identity/credential
binding; it does not elevate privileges or switch routes. The read-only endpoint
companion does not expose these controller actions.

| Action | Initial support |
| --- | --- |
| Shut down / restart | Native Windows SYSTEM; native Linux root with running systemd. Other accounts remain unavailable even if an external policy might grant power privileges. |
| Wake screen / turn screen off | Paired Android ADB shell (UID 2000). This changes the display, not device power. Termux app execution cannot use these controls. |
| Wake-on-LAN | Explicitly configured, unrevoked native Windows/Linux route with an exec grant; the controller sends on its selected private LAN, including while the endpoint is offline. |

Power/display controls require a confirmation showing the device and identity,
with active-job information and a warning about other sessions/transfers/users.
This activity count is advisory, not an atomic idle reservation. Requests never
opt into offline queueing. Their immutable execution window is at most 30 seconds
(25 seconds from the browser); the platform script also checks that window before
invoking the power command, so waiting behind work cannot cause a much later
shutdown/reboot. Clock skew can make the request fail closed. Windows requests
use `/t 0` without `/f`; a nonzero Windows timeout would imply forced closure.
Linux uses normal systemd power operations without force or interactive elevation.
Programs, policies, privileges and platform state can still refuse the operation.
See the platform contracts for [Windows shutdown](https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/shutdown),
[systemctl](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html)
and [Android key events](https://developer.android.com/reference/android/view/KeyEvent).

An accepted job or successful power command does not prove that a machine stopped,
restarted or woke. The panel retains the job link and keeps connectivity evidence
separate. A lost action reply preserves its request ID and offers read-only lookup
among the most recent 100 route jobs plus a recovery-reference download; no action
is automatically resubmitted. No match is not proof of rejection. For older history,
use retained job history/operator tooling with the saved reference. The panel's
pending reference is in memory; save it before leaving the browser.

Wake setup requires an Ethernet MAC and a controller-local, active private IPv4
broadcast interface. Destinations are derived from that interface's subnet;
arbitrary IPs, public networks, remote relays and multicast/zero MACs are rejected.
The firmware/NIC must already support and enable magic-packet wake. The feature
does not change firmware, network-adapter settings, firewall rules or NAT. See
[the Linux wake options](https://www.freedesktop.org/software/systemd/man/latest/systemd.link.html#WakeOnLan=).
The protected dashboard state stores `device-wake.json`, capped at 128 identity-bound
route settings; a changed credential/account requires configuration again. Sending
emits one 102-byte UDP magic packet to port 9 and reports only that the packet was
sent. The same request ID retrieves a receipt without retransmission for ten minutes
in that dashboard process; receipt lookup never sends. Restarting the dashboard
loses receipts, not settings. Requests are rate limited, and a lost receipt remains
unknown. Observe reconnection and verify the device independently.

Acceptance used a real disposable native Windows broker/endpoint/browser to
collect diagnostics, recover a deliberately lost reply without redispatch, save
and restore wake settings and inspect desktop/390-pixel layouts. A delayed
diagnostic poll cannot replace a newer action's status or re-enable its controls;
the browser regression verifies this with a synthetic action and no dispatch.
An isolated UDP receiver observed the actual magic-packet bytes. The same POSIX collector ran
read-only on an enrolled Linux endpoint and Android emulator; Android app scope
denied load-average and netlink inspection and those limits remained visible.
Controlled checks cover route/identity/capability gating and power plans; the
supported-power confirmation preview is simulated, with dispatch forbidden by
the browser test guard. No shutdown/restart, actual hardware wake or Android display
transition was exercised. Installed rollout and platform power acceptance remain
separate gates. The reproducible disposable workflow is in
[the lab helpers](../scripts/lab/README.md#device-details-browser-acceptance).

### Folder navigation and Windows links

A directory listing's `is_dir: false` does not prove that an entry is a regular
file. In particular, Windows directory junctions can appear this way. Opening an
ambiguous entry first inspects the exact selected path, then browses a reported
directory or requests a bounded file read. A read action on a directory offers
a Browse folder action. The endpoint still rejects unsupported file types; the dashboard
does not broaden file access or bypass filesystem checks.

Navigation stays on the selected device, route, profile and path. A delayed
inspection must not initiate another operation after the operator changes
selection or starts a different action. An uncertain or denied request does not
trigger an automatic retry through another path or execution identity.

Windows compatibility junctions such as `My Documents` may allow metadata
inspection but deliberately deny enumeration. The Files page explains the
permission refusal and retains the native error. Return to the parent and choose
the actual folder when appropriate; Tendril does not guess a replacement path,
remove an ACL or switch accounts. Inspect path shows the reported target type,
which is distinct from proving that the original entry is not a link.

### Locations and folder history

Home means the selected endpoint account's reported home. Windows system/service
accounts are labeled **Service home**, Termux has **Termux home**, and root has
**Root home**. The page states the actual file execution account. Root shortcuts
come from reported/visited paths; the interface does not invent a list of drives.
Windows **User folders** is an explicit standard `Users` location on a drive
inferred from a reported `Users`/`Windows` home, not profile discovery or account
impersonation. Its tooltip explains that custom profile locations can differ.

Breadcrumbs show the last successful folder. Back/forward holds up to 40 successful
listings per device/route/profile/account/UID/platform, for up to 24 identities in
memory. Failed paths do not enter history, and Back from a file preview returns
to its folder. Native POSIX, drive and UNC roots retain their boundaries.

Browser `sessionStorage` holds the last successful folder for up to 24 identities,
plus the last selected successful identity. It survives reload in that tab;
browser tab duplication or session restoration can retain a copy. Restoring never submits a job: use Open path
to fetch current contents. Changed accounts are not automatically selected from
old memory. Unavailable/corrupt storage falls back to in-memory navigation, with
a visible storage-unavailable hint. Paths are private local browser data, not
diagnostic payloads. No content or authorization token is stored here.

The #125 browser pass used a disposable native Windows endpoint to navigate
nested folders, read an expected UTF-8 file, use breadcrumbs/back/forward, recover
from a missing path and restore a folder after reload without dispatch. Desktop
and 390 px layouts were inspected without horizontal overflow. Development mode
was exercised during the pass; diagnostic export omitted the fixture content and
paths. This does not imply an installed upgrade or Linux/Android execution.

### Earlier UX baseline — 30 October 2026

The first-pass Windows dashboard binary (`5977fb9a7e4cc394973f8ec89face1e60409a80a0ac795d338bea4fe970836ae`) was exercised through a real browser against an isolated broker and native endpoint. Observed: command execution and output, directory browsing and file opening, UTF-8 create/readback with an independent on-disk content comparison, history after reload, and cancellation reaching a terminal result with an observed-stopped Windows Job Object scope. Device and file views were inspected at desktop and phone-width viewports without horizontal page overflow. The dashboard listener was loopback-only; the disposable device listener used an explicit private address and a single-address allow rule.

The final source additionally shortens interpreter/identity labels, brings accepted file results into view, restores keyboard focus after dialogs, refreshes changed identity metadata and anchors the result drawer footer. These last refinements passed script syntax/lifecycle checks and the focused dashboard Go tests/vet, but were not exercised in a rebuilt browser: automatic approval review blocked the preview restart and the operator chose to publish with that check pending. Focused controlled-DOM regressions cover view isolation, POSIX/drive/UNC parent navigation and refusal to switch from an offline Termux route to an available ADB route. They do not represent real Android execution.

At that earlier baseline, no installed service, physical Android device, main branch or public listener was changed; this is historical evidence, not current rollout status. Later follow-up browser evidence is recorded above; hosted CI and installed acceptance remain separate gates.

### Check and install endpoint update

Issue #135 adds a per-device
**Check and install update** action through the existing `exec` grant. It sends a
typed `agent.update` request only after fresh inventory confirms the selected
device, route, profile and execution identity; the endpoint independently
enforces that grant. The action uses only the configured signed feed and pin and
accepts no caller-supplied URL, local path, signing key or command. ADB is
unsupported. Native Windows/Linux endpoints are eligible; Termux is eligible
only when its updater is configured.

If the endpoint is offline, the request is not queued and reconnect does not
replay it. The terminal job acknowledgement means only that the request was
accepted. Final state comes from the durable supervisor attempt linked to that
job ID: `updated`, `up_to_date`, `failed` or `unknown`, with installed inventory
and reconnect evidence where available. A lost browser response permits
read-only recovery from retained job/attempt history; it never triggers a
second update request. Missing history remains inconclusive. Signature
verification, idle work/terminal/transfer/journal drain, rollback and reconnect
gates remain mandatory. Endpoint shutdown/reboot is not required. Updating the
updater or controller itself remains an explicit bootstrap procedure.

Installed browser runs completed signed endpoint replacement and reconnection
on Windows, Ubuntu and an Android emulator, followed by independent executable
hash and retained-job acknowledgement checks. A disposable Windows run recovered
a deliberately lost accepted reply without another update POST. See the
[31 October acceptance record](DASHBOARD_UPDATE_ACCEPTANCE_2026-10-31.md) for exact
source/version evidence and limits, including physical Android, lifecycle tests
and hosted CI.

## Broker API compatibility

The dashboard expects `GET /v1/jobs` to return `{jobs, total, offset, limit, counts}`. The `jobs` array contains bounded summaries with `job_id`, device/route/profile, operation, state, timing, cancellation status and captured-byte counts. It excludes command arguments, file content and captured output; open the individual job to inspect those retained details. Filters use separate `device_id`, `route` and `state` parameters; `state=active` groups unfinished work and `state=attention` selects exactly the outcomes counted by `counts.attention` (`failed`, `cancelled`, `timed_out`, `expired`, `outcome_unknown`). The attention filter resolves the same SQL set the counts use, so a summary card and the list it links to cannot drift apart. Pagination uses a nonnegative offset and a limit of 1–100 (default 50), ordered by creation time and job ID. Counts describe all retained jobs, independent of filters.

This contract consolidates the work in PRs #21–#23. The initial bare-array response and `tendril-dash` command are superseded by the envelope and `tendril-dashboard`. Upgrade the broker and dashboard together when moving from that initial API. The launcher authorization flow is required even when opening the page locally.

## Build and run

From the repository root, using the Go toolchain required by `go.mod`:

```powershell
.\scripts\build-windows.ps1 -Command tendril-dashboard
```

The [Windows builder](../scripts/build-windows.ps1) selects the GUI subsystem. The assets are embedded in the executable. With an existing protected runtime and client configuration, a manual server start uses:

```powershell
$runtime = Join-Path ([Environment]::GetFolderPath('UserProfile')) 'Tendril'
.\bin\tendril-dashboard.exe -config (Join-Path $runtime 'client\client.json') -listen 127.0.0.1:9460 -state-dir (Join-Path $runtime 'dashboard') -log-file (Join-Path $runtime 'dashboard\stderr.log')
```

The GUI process runs without a console. Once it is listening, open the protected page through the executable's launcher mode:

```powershell
.\bin\tendril-dashboard.exe -open -state-dir (Join-Path $runtime 'dashboard')
```

`-open` verifies the existing listener's ownership and obtains a single-use browser ticket; it does not start another server. The selected browser is opened intentionally. The optional `-log-file` must be an absolute path directly inside the protected state directory; configured server logging appends to that file.

Use one dashboard instance per port. The broker must be running and the client
configuration must remain readable by the dashboard account. Do not put this
configuration, its credential, or captured job output into the repository.

## Windows task installation

The installer uses explicit runtime paths and refuses an unexpected task action,
task identity, running configuration or occupied listener. The runtime root,
binary directory and client config must already grant access only to the selected account,
SYSTEM and Administrators. It creates no firewall rule, proxy, public hostname,
tunnel or port forward.

| Component | Location or setting |
| --- | --- |
| Executable | `<runtime>\bin\tendril-dashboard.exe` |
| Client configuration | `<runtime>\client\client.json` |
| Background task action | Direct GUI executable with `-config`, `-listen`, `-state-dir` and `-log-file` |
| Browser opener | Same GUI executable with `-open -state-dir`; desktop shortcut `Tendril Dashboard` |
| Dashboard launcher key | Protected `dashboard\launcher-9460.key`; created by the server after binding |
| Task | `Tendril Dashboard`, selected account, interactive logon, limited privilege |
| Listener | `127.0.0.1:9460` only |
| Logs and prior binaries | Appended server log at `dashboard\stderr.log`; previous binaries under `dashboard\history` |

To copy and register without starting a new installation:

```powershell
.\scripts\lab\install-dashboard-task.ps1
```

To install and start it now:

```powershell
.\scripts\lab\install-dashboard-task.ps1 -Start
```

The default binary source is the repository's `bin\tendril-dashboard.exe`;
the runtime defaults to `Tendril` beneath UserProfile, and the account and
desktop default to the invoking user. Override `-RuntimeRoot`, `-ClientConfig`,
`-Account`, and `-DesktopPath` when needed. Installing for another account
requires explicit runtime and desktop paths. These parameters preserve an
existing installation without embedding its account or host names in source.
`-SourceBinary` can select a separately built GUI-subsystem executable; console-subsystem inputs are rejected. Re-running the
installer updates only the verified dashboard installation, retains the prior
binary, and restarts it if the task was already running or `-Start` was passed.
It preserves the shared client config and does not touch the broker, endpoints
or ADB task. It creates the browser shortcut without opening it. If an update fails, inspect the error and retained binary before
starting another instance; this helper does not promise automatic rollback.

The task and browser shortcut start the GUI executable directly, without a PowerShell launcher. The installer recognizes the exact earlier PowerShell task/shortcut when migrating a known installation; it still refuses unrelated actions or identities. Legacy wrapper files may remain for compatibility, but the updated task and shortcut do not run them. The task ignores duplicate
starts, has no execution time limit, and requests up to three failure restarts
one minute apart. Those settings do not prove recovery after a real sign-out,
sign-in or host reboot. The dashboard runs only while the selected account has an interactive
session. Its configured server log appends across restarts; the operator remains responsible for retention of that protected log.

## Observe and stop

```powershell
Get-ScheduledTask -TaskName 'Tendril Dashboard'
Get-ScheduledTaskInfo -TaskName 'Tendril Dashboard'
Get-NetTCPConnection -LocalPort 9460 -State Listen
Start-ScheduledTask -TaskName 'Tendril Dashboard'
Stop-ScheduledTask -TaskName 'Tendril Dashboard'
```

After starting, verify one dashboard process and only the loopback listener,
then load the page and confirm a real broker-backed device or job. Task status
alone is not proof of a working dashboard. A task-stop return can precede child
process exit: verify the listener and the exact dashboard executable/config
process have stopped. Never stop unrelated Tendril processes by name.

## Local security boundary

The listener is loopback-only. A protected launcher key, strict Host, Origin
and Fetch Metadata checks, an HttpOnly SameSite=Strict browser session, and a separate CSRF token protect
browser requests from cross-site use and DNS rebinding. The operator credential
is used only between the local dashboard server and the broker. Do not expose
the dashboard through a LAN bind, reverse proxy or tunnel.

The loopback service does not automatically give a session to every local
process: obtaining a launch link requires the protected launcher key. The
installed runtime permits the selected account, SYSTEM and Administrators. Processes running
as those identities can obtain operator access, including granted administrative
device commands and files. Browser safeguards do not protect against a
compromised authorized local account, browser extension, or same-origin script.
Keep the client credential, launcher key and runtime ACLs
protected; avoid displaying sensitive job output in an untrusted session.

The original operation limits and cancellation semantics are described in
[the MVP contract](MVP.md). The dashboard does not expand those grants or
guarantees. Installed/live verification belongs in the handover and verification
record; the commands here alone are not evidence that a deployment succeeded.
