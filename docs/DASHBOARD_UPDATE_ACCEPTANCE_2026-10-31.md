# Dashboard endpoint update acceptance — 31 October 2026

Issue #135, PR
#136. Tested executable source:
`550c9ee5856eb6ded4d6b8b4dbf0c46cc5252935`, with `source_known: true` and
`modified: false`. Later documentation commits do not change that executable
source revision.

## Observed installed workflow

The operator-authorized bootstrap upgraded the controller, endpoint supervisors
and online endpoints while preserving enrolled identities, trust pins and retained
jobs. The controller and Windows endpoint tray processes were refreshed. The
Android notification companion was refreshed on the emulator; the Linux tray
binary was installed without starting a desktop session.

From the installed controller dashboard, opening each eligible device and clicking
**Check and install update** submitted one typed update request. Each supervisor
installed its signed candidate, started a different endpoint PID and observed a
fresh connection on the same route and execution identity. The dashboard matched
the supervisor's `updated` attempt to the original successful job. Independent
post-reconnect commands verified the executable hash against the signed artifact
and found that job retained with its terminal record acknowledged.

| Platform | Observed signed replacement | Verified route |
| --- | --- | --- |
| Windows | 0.1.2 → 0.1.3, replacement and reconnection | Native administrative endpoint |
| Ubuntu Linux | 0.1.2 → 0.1.3, replacement and reconnection | Native administrative endpoint |
| Android emulator | 0.1.2 → 0.1.3, replacement and reconnection | Termux app identity |

Both pilot versions were built from the same clean source revision above; the
version promotion exercised the signed replacement path. This is not evidence of
an arbitrary future source upgrade. The prior installed source was separately
replaced during bootstrap. Automatic polling remains enabled; publishing a new
signed release is still an operator action.

The browser guard allowed only session establishment and the exact selected
device's update request. No power, wake, display or command action was dispatched
through the browser. No page-script error occurred during these update flows.
The controller dashboard remained loopback-only. Temporary artifact listeners,
maintenance tasks and emulator staging port forwarding were removed after use.

## Recovery and supporting evidence

The portable `scripts/lab/dashboard-update-drill.ps1` and
`scripts/lab/dashboard-update-browser.cjs` exercised real compiled Windows
components in an owned disposable runtime. The browser installed a signed
candidate and verified the source/version/hash. A subsequent up-to-date request
deliberately lost its HTTP reply after acceptance; read-only recovery found the
original retained job and matching supervisor attempt without another update
POST. Desktop and narrow layouts were inspected.

Focused dashboard, protocol, broker, endpoint and updater checks cover grants,
exact identity, expiry, acknowledgement ordering, interrupted attempts and
conservative unknown-outcome recovery. These checks support the observed flows;
they do not substitute for installed-platform acceptance.

## Limits

- Physical Android and offline legacy routes were excluded and were not updated.
- ADB is not a supported endpoint-update route.
- No machine shutdown/reboot, sign-in lifecycle, forced crash or rollback was
  induced on installed endpoints. Their future lifecycle behavior is not proved
  by these update runs.
- The updater replaces its endpoint child only. Controller, supervisor and tray
  upgrades remain explicit bootstrap operations.
- Linux desktop tray visibility and the refreshed Android notification's visual
  presentation were not inspected during this update pass.
- Hosted Actions jobs at this source revision did not start because of the
  account payment/spending restriction. Local evidence does not make those
  hosted checks pass. PR integration and main merge remain separate.

Raw runtime records, screenshots, job identifiers and deployment paths stay in
private operator evidence outside tracked documentation.
