# Update experience

Related: #135 (updates), #18 (management UI). Research checked 17 November 2026.

## Chosen flow

Press **Update** on a device or **Update broker** to see **Checking for updates…**
immediately. The bar stays indeterminate while the manager checks its signed
feed. If the manager confirms the installed version is current, the console
shows **No updates found** and hides the bar. When a release is available, the
same click carries the update through to **Updated**. Details and history are
available under the information control for the device.

The existing independent supervisor downloads and verifies a signed candidate
while the current endpoint remains running. It waits for acknowledged idle work,
saves rollback material, swaps the binary, and verifies the new process and
connection before reporting completion. It does not reboot the device. A guarded
recovery request still requires the explicitly enabled native-Linux policy and
all existing retained-work checks.

The manager reports downloading, verifying, waiting for active work, installing
and reconnecting. Download percentages use received bytes and the signed artifact
size. The bar fills when the manager confirms installation. The console matches
progress and the final result to the current request. Failed checks, rollback and
lost connections have their own status. The request reference survives a page
reload so the console can retrieve the result without submitting another update.

## Methods considered

| Method | Fit for Tendril |
| --- | --- |
| Stage, verify, drain, atomic replacement and health-checked rollback | Fits the existing cross-platform supervisor and durable-job contract. Keeps running work intact; the endpoint connection briefly reconnects during replacement. |
| Side-by-side / A-B installation | Useful for retaining a known-good image and switching only after verification. Whole-system A-B tools generally target boot slots; they do not make a command-executing process transparently replaceable. |
| Process/socket handover | Can avoid connection loss when software explicitly transfers live state and resource ownership. Requires a new execution-worker and terminal/transfer ownership contract; sharing the current journal between concurrent endpoints is unsafe. |
| OS installer restart coordination | Useful for future package servicing; it can reduce whole-machine reboots but still restarts affected processes. It does not supply Tendril's job identity, result reconciliation or progress model. |

“Uninterrupted” here means the console remains usable, the machine stays on and
running work is allowed to finish. New remote work briefly pauses during the
swap. It is not a claim that existing endpoint sockets survive process replacement.

## Sources and implications

- [The Update Framework](https://theupdateframework.io/docs/overview/) separates
  trusted discovery/download from installation. Keep signature, hash, expiry and
  version checks independent of presentation. Tendril's existing pinned manifest
  format is not a complete implementation of TUF's multi-role/key-rotation model.
- [Sparkle customization](https://sparkle-project.org/documentation/customization/)
  separates update checks, downloading and installation policy. A manual click
  need not become a series of prompts; it does not enable background installation.
- [RAUC slot selection](https://rauc.readthedocs.io/en/v1.15/basic.html) updates an
  inactive slot, illustrating the value of keeping a known-good version available.
- [systemd file-descriptor store](https://systemd.io/FILE_DESCRIPTOR_STORE/) can
  preserve connections/state across compatible service restarts. This requires
  application cooperation and is not a portable drop-in for Windows/Termux.
- [Windows Restart Manager](https://learn.microsoft.com/en-us/windows/win32/rstmgr/about-restart-manager)
  reduces reboot requirements by coordinating affected application/service restarts.
- [Microsoft progress guidance](https://learn.microsoft.com/en-us/windows/apps/develop/ui/controls/progress-controls)
  distinguishes measured progress from unknown duration and permits nonmodal work.

## Observed acceptance

Native tests, vet and focused progress/refusal checks passed. A disposable
Windows broker, independently connected updater and real browser exercised one
inventory Update click while a harmless command was still running. The command
completed successfully; the signed candidate's installed hash, version and source
revision matched, and the bar reached completion only after the authenticated
supervisor result. Reloading during the update recovered the original job.

A subsequent up-to-date check deliberately lost its HTTP reply. Reload recovery
found that exact retained request without a second submission. Keyboard-operated
info disclosure and Escape, desktop/mobile layout, and the absence of browser
script errors were checked. The fixture enables supervisor control only after
enrollment has persisted the device identity and capability grants.

The installed desktop package was verified against its package hashes and retained
its dark theme and connection settings. A fresh native-window visual check remains
unverified. Windows and Linux binaries were built from clean source; the browser
upgrade evidence is for Windows. The current change does not establish zero socket
interruption, Android upgrade acceptance, or fleet-wide deployment.
