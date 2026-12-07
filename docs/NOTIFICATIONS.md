# Device notifications

Issue #137 adds **Send
notification** to dashboard device details and a `notify` MCP tool. They send a
short plain-text OS notification to the explicitly selected device route and
current recipient session. Opening the form, typing and cancelling do not send.

The controller, endpoint and desktop tray need this feature's build. Windows
uses the signed-in active console user's Tendril tray. Ubuntu requires one active
graphical logind session, that session's tray and a freedesktop notification
service. Headless machines and ambiguous sessions are unavailable. Android uses
the selected Termux app's `termux-notification` provider; Termux:API and Android
notification permissions must be installed/enabled. ADB does not implement this
operation. Android discovery checks the provider executable, not whether Android
will show a banner. Windows RDP/multiple-recipient selection is outside this version.

## Request and delivery contract

The broker operation is `notification.send`, authorized by the existing `exec`
grant. Supply exact `device_id`, `route`, `profile`, a retained `request_id`,
`notification_session` from fresh device inventory, `notification_title` and
`notification_message`. The dashboard additionally binds the displayed device
identity. A changed session requires an intentional new selection.

Titles contain 1–60 UTF-16 code units; messages contain 1–240. Blank text, invalid
UTF-8 and controls are refused (message line feeds/tabs are allowed). Text is
literal; the Linux body is escaped for notification-service markup. There are no
URL, executable or click-action parameters. Title and message are retained in
ordinary job history, so do not include secrets.

The job expires after 30 seconds, refuses offline queueing and does not dispatch
again after reconnect. Execution timeouts cannot exceed 30 seconds. Session and
connection state are checked at admission and execution. The endpoint and local
companion recheck the broker-issued expiry immediately before calling the
provider, including after slow discovery or receipt persistence. Desktop
companions persist consumed job IDs before calling the OS;
repeated or ambiguous requests cannot automatically display twice. Local delivery
is limited to one request per second. Receipt storage is bounded and retains IDs
for at least 24 hours, longer than the admission window.

`succeeded` means the provider accepted the request. It does **not** prove a banner
was visible, retained in notification history, clicked or read. OS notification
settings and focus modes can suppress presentation. A failure after submission
may be `outcome_unknown`; inspect the original retained job instead of resending
with a new request ID. Dashboard lost-reply recovery only reads history.

## MCP usage

Discover tools and call `devices` first. Then call `notify` with:

```json
{
  "device_id": "<exact device ID>",
  "route": "native",
  "profile": "<granted profile>",
  "request_id": "<unique ID retained before submission>",
  "notification_session": "<current session_id from devices.notification>",
  "title": "Task complete",
  "message": "Your requested export is ready."
}
```

The adapter waits up to eight seconds and returns the durable job ID in structured
content and the JSON text fallback. Use `job` for completion/recovery. Older MCP
processes must be relaunched to discover the new tool; updating a file does not
replace a running MCP session.

## Local transport and operational limits

Windows uses a local named pipe restricted to SYSTEM and the current user. Remote
pipe clients are rejected. Kernel pipe PID/session metadata and the active user's
SID identify the peer; querying a SYSTEM image from the tray is optional when OS
permissions prevent it. The endpoint verifies the tray process image and user,
and uses identification-only SQOS so the tray cannot impersonate SYSTEM. The tray
modifies its own branded notification icon through Shell_NotifyIconW; it launches
no console or PowerShell process for delivery.

Linux uses a UID-verified Unix socket in the canonical user runtime directory and
checks the tray process and its exact active logind session before delivery. Each
tray instance has a new socket/nonce, so an inert pathname from a killed tray does
not block a restart. Discovery is bounded to 128 candidates and six seconds.
Unusual crash accumulation may require operator cleanup of verified-dead socket
paths; never unlink a live companion socket. No new TCP listener is introduced.

## Verification

A real disposable Windows broker and SYSTEM endpoint reached an unprivileged
native tray through the dashboard. The OS API accepted one test notification.
The browser deliberately lost the accepted HTTP reply and recovered that exact
durable job without another POST. Cancelling a draft sent nothing. Desktop and
390-pixel layouts were inspected; a simulated recipient change disabled a stale
draft. The guarded browser runner permits only notification/session POSTs, never
power, commands, wake or updates. This is provider acceptance, not a human reading
receipt. Installed-host and Android/Linux observations are recorded separately.

Installed acceptance on 31 October 2026 used signed endpoint release **0.1.5**,
clean source `96765e110d7ed6c7755741d86b0db79c59cc718a`. Windows, Ubuntu and the
Android emulator reconnected after dashboard-triggered replacement; independent
installed executable hashes matched their signed artifacts. The controller and
Windows trays were updated explicitly, preserving broker configuration and
enrolled credential bindings. The Ubuntu tray binary was installed without
starting a graphical session. Existing update supervisors and the Android status
companion were retained; they are separate components, not replaced by endpoint
updates.

The installed Windows SYSTEM endpoint reached its user's native notification
service. On the emulator, Android's notification manager retained the exact job
tag, title and message. Both final-build browser sends recovered deliberately
lost accepted replies with one POST. An independently connected installed stdio
MCP adapter discovered `notify` and recovered the existing successful Windows job
using its original request ID, preserving structured and text results without a
new notification. Existing MCP connections keep their old catalog until
reconnected; no active harness process was terminated.

Ubuntu reported `no_session` because no user graphical session was active; visible
Linux delivery remains unverified. Android's observed notification channel was
silent, so notification-manager retention is not evidence of a heads-up banner.
No claim is made that a person saw or read either message. Physical Android,
shutdown, reboot and display transitions were excluded. Temporary fixtures and
artifact listeners/forwarding were removed; installed services retain their
existing private listener boundaries. Hosted Actions failed before job steps
because of the account billing/spending restriction, not an observed regression.

Focused source checks cover grant/target/session freshness, bounds and strict
payloads, disconnect settlement without redispatch, retained receipts and MCP
recovery handles. These support, rather than replace, the native workflow evidence.
