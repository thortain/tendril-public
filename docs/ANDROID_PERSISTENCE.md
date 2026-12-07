# Android availability and paired ADB recovery

Issue #141 adds an opt-in native
Android companion and controller-side wireless ADB recovery. They improve
recoverability; they do not make Android an unrestricted, permanently online
server. Termux and ADB remain separate identities and permission routes.

## Native companion

`android/companion` builds `com.tendril.companion`, labelled **Tendril**, with the
shared vine/USB logo and a monochrome notification icon. It targets API 36 and
requires API 26 or newer. The APK has no network permission, enrollment keys or
broker credentials. It supervises the existing enrolled Termux installation
through Termux's documented, user-granted `RUN_COMMAND` interface.

The app provides **Keep agent available**, **Check now**, **Pause recovery**,
**Open dashboard**, opt-in **Resume recovery after restart**, battery/permission
guidance and separate agent/debugging status. Recovery is off on first install;
startup after boot is independently off until selected. A visible foreground
notification includes a pause action. Pause stops recovery, leaving existing
agent work running. A Termux-side pause marker also prevents recovery.

The service invokes only the installed `tendril-companion` helper with fixed
`ensure` or `dashboard` arguments. There is no exported command-taking service.
Replies use a one-shot explicit PendingIntent, an unpredictable request nonce,
a 20-second deadline and bounded JSON. Diagnostic history keeps only the latest
20 fixed status codes and timestamps, not command output or browser tickets.
Healthy checks run every 30 seconds; failures back off to five minutes. Each
check holds a short, bounded wake lock; Termux's runtime wake lock and battery
settings are separate and consume additional power.

The helper holds a local lock, checks exact process arguments under the Termux
UID, refuses conflicting processes and starts only missing components. It
prefers the configured update supervisor, preserving the endpoint config,
identity and journal. A surviving supervisor is allowed to recover its own
child; a healthy endpoint is never duplicated. Connected status requires a
fresh presence record matching the observed endpoint PID. Recovery never
re-executes arbitrary jobs or turns an unknown outcome into success.

**Open dashboard** obtains a single-use localhost ticket through the tray's
ownership handshake and opens it from the visible Android activity. The app
accepts only the canonical `127.0.0.1:9460` URL. The ticket exists only in the
private callback and browser launch, not preferences/history. The explicit
`tendril-tray -launch-url` option is for trusted local companions; do not log,
persist or send its output through broker jobs. The long-lived launcher key
stays in Termux.

Android force-stop is respected. Merely opening Tendril after force-stop does
not resume recovery; **Keep agent available** is the explicit resume action.
If Termux is stopped, open Termux first. The boot receiver runs only after
unlock and only when both recovery and boot startup are enabled. It does not
use direct boot, alarms to defeat force-stop, accessibility control, device
owner privileges, root or battery-policy bypasses.
Replacing the APK resumes previously enabled recovery independently of the boot
preference, while still respecting a recorded user stop.

## Setup

1. Enroll the normal Termux route and configure its `presence_file`. Use the
   installed layout under `$HOME/.local/{bin,share/tendril}`. Install Termux's
   `jq`, `util-linux` (`flock`) and `coreutils` (`timeout`) packages if missing.
2. Copy the two companion shell scripts into private Termux storage, then run:

   ```sh
   bash install-companion-helper.sh companion-helper.sh
   ```

3. Back up `~/.termux/termux.properties`, set `allow-external-apps = true`, and
   run `termux-reload-settings`. Android's separate **Run commands in Termux**
   permission is broad: grant it only to trusted apps such as this companion.
4. Install a consistently signed companion APK and the matching tray build
   with `-launch-url` support. Open Tendril and select **Keep agent available**.
   Complete its Termux and notification permission prompts. Exempt both apps
   from battery optimisation if continuous access is required.
5. Confirm **Agent connected**, use **Open dashboard**, then enable restart
   recovery if desired. Treat **Wireless debugging: enabled** as a setting,
   not proof that a controller is connected.

Build with the installed Android SDK/JDK; no Gradle download is needed:

```powershell
./scripts/android/build-companion.ps1 -SdkRoot <android-sdk> -JdkRoot <jdk> `
  -KeyStorePath <protected-signing-keystore> `
  -KeyStorePasswordFile <protected-password-file>
```

The SDK needs platform 36 and build-tools 36.1.0. Without signing parameters the
script produces an unsigned APK for a separate signing step. Signing identities
and password files stay outside the repository. Keep the signing identity for
future APK upgrades. Endpoint signed updates do **not** automatically update
this APK or the recovery helper; those remain explicit companion updates.

For removal, pause the native app first, then run `uninstall-termux.sh`. It
persists the helper's pause marker before stopping the tray, supervisor and
endpoint. Default removal retains enrollment/journal state; `--remove-state`
ends enrollment. Remove the APK through Android Settings. Reinstallation does
not silently clear the retained pause marker; run `tendril-companion resume`
inside Termux when recovery is intentionally wanted again.

## Paired wireless ADB on the controller

Keep the existing ADB server bound to controller loopback. Perform normal
Android wireless pairing once under that server's account. Recovery does not
pair a device, display/reuse a pairing code, enable debugging, start/kill the
ADB server, change listener interfaces or enable legacy TCP/5555.

For an existing enrolled ADB route, replace the fixed `adb_serial` selector
with `adb_wireless_serial`, set to the hardware `ro.serialno` verified during
setup. These two settings are mutually exclusive. Other route credentials,
device ID, `profile: "adb-shell"` and `capabilities: ["exec"]` stay unchanged.
Use an absolute `adb_path`. The pairing registry defaults to the executing
account's `.android/adb_known_hosts.pb`; `adb_known_hosts_file` can explicitly
select the authorized server account's absolute registry path. It reads paired
service GUID metadata only, never private ADB keys. Missing or malformed
pairing metadata fails closed.

Before connecting and before each dispatch, the bridge:

- Finds one `_adb-tls-connect._tcp` advertisement for the configured serial.
- Requires its exact service GUID in ADB's existing pairing registry.
- Rejects public addresses, DNS names, legacy services/port 5555 and ambiguous
  advertisements or transports; only literal private or loopback addresses qualify.
- Connects the selected address when necessary, then verifies `ro.serialno`
  and enabled wireless debugging over the selected transport.
- Dispatches with the verified numeric transport ID, preserving literal argv
  quoting and the existing conservative unknown-outcome rules.

Permission denial or identity mismatch does not select another device, USB or
Termux. mDNS and `ro.serialno` are selection checks, not an independent device
attestation scheme: transport trust still depends on the configured ADB server
and Android pairing. ADB transport IDs are scoped to that server's lifetime;
replacing/restarting it while a command is in flight is unsupported. Revoking
pairing or turning off wireless debugging requires explicit setup again.

Android 17 with current platform tools adds trusted-network wireless debugging
behaviour, but this implementation does not turn that setting on automatically.
Availability on older Android versions and OEM firmware depends on the phone's
debugging, network and power policies.

## Evidence and limits — 31 October 2026

On an Android 16/API36 x86-64 emulator, the signed pilot APK was installed and
its real permission flow exercised. The foreground service received the fixed
helper's result; missing external-app setup showed an actionable error. Pause
survived reopening, and a force-stopped companion stayed stopped until explicit
resume. The app opened the authenticated local dashboard in the actual browser.

A missing tray recovered during periodic checks. A separate endpoint/supervisor
recovery check waited for the endpoint's acknowledged-idle handoff before
stopping those emulator processes. The native service restarted them and the
same enrollment/Termux UID reconnected; config readback was unchanged and no
journal job became `outcome_unknown` during this idle check.

The foreground service also resumed after an APK replacement with boot recovery
disabled, and the boot preference persisted after being selected. This verifies
package-replacement recovery and configuration only, not an actual reboot.

Wireless acceptance used normal Android pairing, real mDNS discovery, ADB's
actual pairing registry, TLS connection and literal shell execution. It worked
again after wireless debugging was toggled and Android selected a different
port. Emulator NAT required a temporary, verified loopback-only forward and
translation of the discovered address in the test harness. These forwards were
removed. This is real emulator TLS/transport evidence with a translated network
address, not evidence of a physical phone's Wi-Fi reconnect behaviour.

Focused source checks cover unsafe discovery, ambiguity, unpaired/malformed
registries, identity mismatch, authorization failure and port/transport changes.
The opt-in live test is `TestWirelessADBLiveEmulatorRecovery`; ordinary test runs
skip it unless an operator prepares its emulator-only fixture.

Affected endpoint/presence checks and vet passed locally. Windows endpoint/tray
packages retain the GUI subsystem. The updated uninstall drill ran in isolated
Linux fixtures, including a configured presence path, updater stop, pause-marker
retention, unrelated-process survival and refusal to delete under a stuck
process. It did not uninstall an enrolled device.

Real reboot/unlock startup, prolonged unplugged Doze, OEM task killing, Android
17 trusted-network behaviour, physical-phone deployment and APK auto-updating
remain separate acceptance work. No phone, system shutdown or reboot was used
for this feature. The pilot is not an uninterrupted-uptime guarantee.

## Platform references

- [Termux RUN_COMMAND contract](https://github.com/termux/termux-app/wiki/RUN_COMMAND-Intent)
- [Android foreground services](https://developer.android.com/develop/background-work/services/fgs)
- [User stopping a foreground app](https://developer.android.com/develop/background-work/services/fgs/handle-user-stopping)
- [Android ADB setup](https://developer.android.com/tools/adb)
- [ADB Wi-Fi architecture and pairing](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/docs/dev/adb_wifi.md)
