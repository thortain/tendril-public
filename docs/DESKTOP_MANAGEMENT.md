# Desktop management preview

Related to dashboard #18 and
packaging #12.

Tendril Management is a Windows x64 desktop application containing the same
management interface as the browser dashboard: devices and exact routes,
commands, files, retained job history and diagnostics. It requires an existing
operator client configuration and reachable broker. No AI account, provider
credential, external harness or endpoint re-enrollment is required.

The preview uses .NET 10 WinForms and the Microsoft Edge WebView2 runtime.
The package includes the .NET runtime, dashboard companion and CLI. WebView2
must already be installed. The host stays at ordinary user privilege; it neither
installs nor restarts the broker or endpoints. This desktop client is separate
from the endpoint setup wizard under development.

## Build and install

From PowerShell 7 with .NET 10 SDK and the repository's Go toolchain:

```powershell
./desktop/build.ps1 -GoExecutable <go.exe> -PackageVersion 0.1.0-preview.1
./dist/management-0.1.0-preview.1/Install-Management.ps1 -ClientConfig <absolute-client.json>
```

Select a new preview package version for updates. It installs alongside the
running version. Close the existing window and reopen the shortcut when ready
to switch. The per-user installer verifies package hashes before
and after copying, creates Desktop/Start Menu shortcuts, and registers an
uninstall entry. It preserves previous version directories and user settings.
An unexpected existing directory ACL is refused; upgrades verify already
protected folders without rewriting their permissions. No reboot or autostart
task is required. The unsigned preview is not a signed production installer.

Open **Tendril Management** from either shortcut. **Workspace** offers reconnect,
configuration selection and **Open web interface**. Both surfaces default to
dark mode and include a remembered light/dark toggle. Only appearance is kept in
local browser storage; no operator credential or remote job content is added to it.

## Connection and lifetime

The app starts its own hidden companion on literal IPv4 loopback (default
127.0.0.1:9462) with a separate protected user-state directory. The existing CLI
performs the shared launcher ownership proof and single-use session handshake;
no operator token enters the browser. A port collision fails closed. The app
does not reuse a foreign listener, change firewall rules or open a LAN/WAN route.

WebView2 admits only that companion's origin. External navigation, popups,
host objects, web-message bridges, password saving and privileged permissions
are disabled. Local downloads use an explicit save dialog. These restrictions
follow [Microsoft's WebView2 security guidance](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/security).

Closing the app closes its Windows Job Object and its own companion. The broker
and accepted remote jobs have separate lifetimes. A duplicate app launch
activates the existing window. Reopening obtains a new launch ticket and reloads
the broker's inventory/history; it never resubmits a prior command. A browser
opened through this companion needs the desktop app to stay running.

The desktop checks the active Windows logon and listens for its lock,
disconnect and sign-out events. It keeps its current document, selected job
and unsent text when restoring a browser session. A transient network failure
retries read-only refreshes. Accepted commands remain with the broker.
The desktop refuses to trust a different service on the companion's port.

Windows lock or **Workspace → Lock workspace** covers the view and closes the
owned companion, revoking its browser sessions and unredeemed tickets. A
verified Windows unlock observed by the running application restores the view.
After one hour idle or 24 hours from verification the desktop offers **Unlock
with Windows Hello**. If Hello is unavailable, lock and unlock Windows with
the console running. Cancelling verification keeps the workspace locked.
A protected timestamp record is bound to the current Windows logon so closing
and reopening the app cannot restart its idle or overall timer. A new logon
starts a new session. The local desktop trust boundary is the Windows operator
account that can already read the broker client configuration.

For named sign-in through an identity provider in a separate system browser,
see [the dashboard operator configuration](DASHBOARD.md#named-operators-with-sso).

## Verification and limits

Native desktop builds, launcher origin/URL checks, protected settings readback,
ACL upgrade/refusal regression, shared dashboard tests and JavaScript syntax
checks passed. Installed desktop observation verified authenticated live
inventory, retained history and theme persistence across close/reopen. Closing
the desktop ended its owned companion while the broker remained running;
anonymous API access returned 401 and the companion bound only to loopback.

No installed endpoint command, power operation or file mutation was used for
this desktop acceptance. Device operations retain the web UI's existing grants,
confirmation and unknown-outcome behavior. Other Windows versions, clean-machine
WebView2 provisioning, signing, uninstall execution, download-dialog handling
and forced host crash recovery remain unverified.

For repeatable session acceptance, set `TENDRIL_SESSION_PACKAGE` to a built
Windows management package, `TENDRIL_PLAYWRIGHT_MODULE` to Playwright and
`TENDRIL_CHROMIUM` to Chromium. Run
`go test ./internal/dashboard -run TestPackagedBrowserSessionRecovery -count=1 -v`.
It starts a disposable loopback broker and the packaged companion, opens a
retained job, interrupts a read, clears the browser cookie and exercises the
in-page desktop ticket exchange with the packaged CLI. It checks the job,
document identity, browser logout and absence of broker writes. The desktop
lease checks run with `dotnet run --project desktop/tests/DesktopChecks.csproj`.

To include the native WebView2 host, publish `desktop/session-checks` into a
separate test directory and copy the package's dashboard and CLI executables
alongside it. Set `TENDRIL_NATIVE_SESSION_CHECK` to that test executable. It
uses the real management window and private companion with a simulated Windows
logon source and the same disposable broker. It checks automatic renewal,
revocation of the pre-lock cookie and the selected job after unlock. It does
not prompt the operator or change the workstation's lock state.
