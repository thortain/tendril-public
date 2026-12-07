# Android provisioning helpers

For opt-in foreground recovery, a branded launcher/notification, pause and
boot controls, use the [native companion guide](../../docs/ANDROID_PERSISTENCE.md).
`build-companion.ps1` builds the APK; `install-companion-helper.sh` installs its
fixed Termux helper. Existing enrollment remains in Termux. The native app is
an alternative recovery surface; it does not need the Termux:Boot add-on, grant
ADB permissions or establish a tested reboot guarantee by installation alone.

Use these only after selecting and verifying the intended ADB device. Runtime
execution belongs to the Termux application UID; `adb shell` is a separately
paired route under Android UID 2000. Do not use one as a fallback for the other.

The installer needs initialized Termux. Optional boot startup needs matching-
signature Termux:Boot, opened once. The lab MVP uses F-Droid Termux 0.118.3 (1002) and
Termux:Boot 0.8.1 (1000). Both APK signatures were verified with Android SDK
`apksigner`; their signer SHA256 is
`228fb2cfe90831c1499ec3ccaf61e96e8e1ce70766b9474672ce427334d41c42`.
Downloads: [Termux](https://f-droid.org/en/packages/com.termux/) and
[Termux:Boot](https://f-droid.org/en/packages/com.termux.boot/).

## Enrollment capabilities

Create a standard new Termux enrollment with this operator-side specification:

```json
{"name":"Android endpoint","route":"termux","profile":"termux-app"}
```

The broker defaults omitted or `null` capabilities to `exec`, `files.read`,
`files.write`, `files.list`, `files.stat` and `transfer`. This enables resumable
binary downloads from Android and uploads to it. The signed enrollment reply
saves the same grants in the endpoint configuration; the installer must not
invent or override grants locally. Explicit capability lists remain exact.
An empty list is rejected, and custom profiles, ADB, or enrollment naming an
existing `device_id` require explicit grants.

Existing installations keep their grants after an upgrade. To add `transfer`,
use an authorized re-enrollment with the existing device ID and full intended
capability list, then complete enrollment on the endpoint. Follow the
[identity operations](../../docs/OPERATIONS.md#device-certificate-renewal) procedure;
do not edit only one side's capability list. Verify the device's returned
capabilities and a scoped transfer before reporting it enabled. Files must be
readable/writable by the Termux UID. Shared-storage access still requires the
normal Android permission; private files belonging to other apps remain outside
that access.

## Provisioning

1. Put the endpoint binary, pinned broker CA and initial endpoint config in a
   protected local staging directory. The initial config has no `token_file`.
   Keep device IDs and reports outside Git. Generate each device's private key
   inside Termux through `-prepare-enrollment`; it never leaves the phone.
2. Create a JSON manifest mapping exact URL paths, such as `/phone/endpoint`,
   `/phone/ca`, `/phone/config` and `/phone/reply`, to their public files. Start
   `bootstrap_bridge.py --manifest <file> --reports <directory>`. It binds only
   `127.0.0.1:18765` and neither lists directories nor prints requests or reports.
3. Run `adb -s <selected-device> reverse tcp:18765 tcp:18765`. This is a
   temporary USB/local-emulator transport. It does not enable ADB TCP/5555.
4. With the selected phone unlocked and Termux foreground, use
   `termux_command.py --adb <adb-path> --serial <selected-device> --script <file>`
   to type a non-secret bootstrap command. Fetch and execute `install-termux.sh`
   from the bridge with its bridge base URL and locally verified binary/CA
   SHA256 arguments. Never place enrollment secrets in typed input or serve
   tokens/private keys through the bridge. The installer posts only its public
   CSR. On the controller, `tendril-enroll-csr` consumes the protected enrollment ticket
   locally and writes the public reply to the manifest's reply path. The
   endpoint verifies that reply against its local private key and pinned CA.
5. The installer uses the live Termux `$HOME` and `$PREFIX`, sets private
   permissions and starts the endpoint. Pass the fourth argument `boot` only
   after the matching add-on has been installed and opened once. Read the enrolled device's actual
   identity from the broker, run a command and verify file contents there.
6. Stop the temporary bridge, remove its named ADB reverse mappings and remove
   consumed enrollment tickets from staging once enrollment is confirmed. Persistent
   phone keys remain in its app-private runtime directory.
7. To remove the endpoint, run `uninstall-termux.sh` inside Termux. It stops the
   endpoint and removes the binaries and boot entry, retaining the runtime
   directory unless `--remove-state` is given; removing the runtime ends the
   phone's enrollment.

The installed launch command is `$HOME/.local/bin/start-tendril`, using
`$HOME/.local/share/tendril/config.json`. Startup requests a Termux wake lock;
this can use additional battery and does not prevent every Android termination.
Force-stop requires opening Termux and restarting the endpoint. Optional boot scripts are
configured only when requested; an actual reboot must be recorded separately before
claiming restart verification. No global battery policy is changed here.

On the physical Android 17 lab phone, Play Protect blocked the older-target
Termux:Boot add-on. That warning was dismissed without overriding it or disabling
Play Protect. The main Termux app remains installed and usable. The emulator
accepted the same add-on and its initial launch was observed. These are distinct
installation outcomes; neither establishes a tested reboot recovery guarantee.

The helper normalizes Windows script line endings before typing so CR bytes do
not become part of shell paths or curl URLs. It accepts a file rather than
interpolating arbitrary shell text through PowerShell and ADB. Keep typed
commands short: large injected terminal commands can lose input events. Stage
longer non-secret scripts through the exact-path bridge and type a short fetch
command, then verify its observed outcome before retrying.

For a USB-only emulator broker connection, explicitly configure its broker as
`localhost:9443`, retain the pinned controller TLS server name, and start
`emulator_tls_bridge.py --broker <private-broker-hostname>`. This helper binds
only `127.0.0.1:19443` and forwards unchanged TLS to the private LAN broker.
Add `adb reverse tcp:9443 tcp:19443`. Document this route separately from a
physical phone's direct private LAN connection.

Build real Android PIE binaries with `build-android.ps1`, Go 1.27.3 and Android
NDK r30 (30.0.16248370). The helper targets API24, enables cgo for Android's native
DNS resolver, and supports `arm64` and `amd64`. A generic Linux binary or a
successful crossbuild alone does not establish native runtime support.

## Observed lab operation

On 28 October 2026, a physical phone (Android 17/API37, ARM64) and
an emulator (Android 16/API36, x86-64) enrolled and executed native
Tendril jobs inside their distinct Termux application UIDs. Both completed a
create/execute/read file round trip with literal punctuation and UTF-8 text.
The physical phone connects directly to the controller's private LAN hostname; the
emulator uses the explicit local ADB reverse and TLS forwarding helper above.

The emulator completed an in-flight job after its dedicated TLS forwarding
process was stopped and restarted. A duplicate submission recovered the same
job and a fresh read found one invocation in the persisted ledger.

For a separate crash recovery check, a bounded emulator job appended an
invocation ledger and remained running. Only the emulator endpoint process was
killed, then restarted with its existing journal. It reported the interrupted
job as `outcome_unknown`; a new MCP read still found exactly one invocation.
The original child could finish naturally, so this verifies conservative crash
recovery and no re-execution, not child termination after an endpoint crash.

The physical phone executed a new MCP job and read the persisted cross-device
report while its screen was off and keyguard locked. It remained USB-powered
and had the installed Termux wake lock; this is not a deep-Doze, unplugged-idle,
reboot or force-stop guarantee. The temporarily extended screen timeout was
restored to the observed original value of five minutes.

A separate phone job started a shell with a `sleep` child. MCP cancellation
returned `cancelled`; a subsequent MCP command found both recorded processes
absent from `/proc`. This checks the ordinary POSIX parent/child case without
claiming control of deliberately detached processes outside its process group.
The temporary bootstrap listener and both bootstrap reverse mappings were then
removed. Both endpoints still executed jobs; only the emulator's documented
private TLS forwarding route remains necessary for its connection.

## Viewing a generated file

Opening a shared-storage `file://` URL in HTML Viewer failed on the tested
phone. Termux's granted `content://` URI works, but Termux 0.118.3's provider
also requires its documented `allow-external-apps=true` property. During the
verified demonstration, that property was temporarily enabled, settings
reloaded, a copy of the synthetic report opened using `termux-open`, and HTML
Viewer selected through the separate Tendril ADB route. The original properties
file was then restored byte-for-byte. No Android RUN_COMMAND permission was
granted to another app. See the upstream
[Termux provider implementation](https://github.com/termux/termux-app/blob/v0.118.3/app/src/main/java/com/termux/app/TermuxOpenReceiver.java).

The visible report and its expected Windows-to-Ubuntu-to-Android content were
verified. A screenshot was captured through the Tendril ADB route using
`sh -c 'screencap -p | base64'`, then decoded from the full CLI job output.
Direct binary `screencap` output through this shell route had expanded CR/LF
bytes and did not produce a valid PNG. Do not promise unmodified arbitrary
binary output from the ADB shell route; use an explicit encoding or file
transfer and validate the recovered bytes.

After a physical-phone restart or Termux force-stop, open Termux and run:

```sh
nohup "$HOME/.local/bin/start-tendril" >/dev/null 2>&1 < /dev/null &
```

The endpoint's state-directory lock prevents a second instance. Keys,
configuration and journal remain under `$HOME/.local/share/tendril`; do not
delete these to repair connectivity. The phone has no working Boot add-on in
this installation, so automatic reboot recovery is not claimed.
