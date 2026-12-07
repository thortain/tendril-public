# Console and automatic updates

## Process recovery

For #183, the supervisor watches its own child's local heartbeat independently
of broker availability. After that PID has published a fresh heartbeat, ninety
seconds without further local progress triggers process recovery. This is not a
job deadline: healthy long jobs, offline networking and progressing replay keep
their process. Startup before the first heartbeat has no forced time limit;
missing initial presence remains an unverified starting state. Supervisor gaps
after sleep or an update transaction get a fresh observation window.

An unresponsive process is treated as a crash: its owned process tree stops.
Any interrupted execution retains an unknown outcome and is never automatically
executed again. Recovery preserves enrollment, journals and transfer evidence.
Crashes and failed launches retry after 5, 10, 20, 40, then 60 seconds, with the
delay resetting after ten minutes of fresh local heartbeats. A bounded durable
recovery summary records the reason and attempts; fixed-vocabulary process
health travels separately from the update result.

Windows supervisor and installation-manager service startup configures and
reads back native SCM restart actions (5/15/60 seconds) and reported-failure
recovery for that exact service/process. Explicit Stop/Shutdown reports success
and stays stopped. There is no scheduled recovery task, reboot action, new
listener or automatic software upgrade. Linux and Termux retain their native
service/launcher ownership; the child watchdog is shared. Recovery of the whole
supervisor still depends on the installed OS service manager, and Android
force-stop or host power loss is not solved by this watchdog.

When a Windows broker and an endpoint use separate installation roots on the
same computer, the controller manager keeps `TendrilInstallation`. Provision
the endpoint manager with `-InstallationService TendrilAgentInstallation`; its
protected configuration selects only that fixed service name. The two services
retain independent state, trust checks and update requests.

Qualification: real child-process crash/stall recovery, heartbeat/backoff and
service lifecycle tests, plus a disposable Windows SCM crash, reported-failure
and operator-stop drill. This does not establish long-duration fleet reliability.

## Signed endpoint updates

Related work: #13.
For a managed installation, the device's **Update** action installs the signed
endpoint and supervisor together. The desktop console has an **Update broker**
action for the Windows controller. See [Complete installation releases](#complete-installation-releases).
Publishing a signed release and applying it are separate operator actions.

Candidate version probes use context-owned process cancellation and wait for
their child to finish. A deadline expiring before process creation completes
must return a refusal, never dereference an unstarted process or move the live
binary. The execution/output deadline cannot interrupt an OS call already
creating the child; cancellation is applied when that call returns.

The legacy endpoint supervisor owns one endpoint child. In automatic mode it
polls its endpoint-only feed every 15 minutes by default. In manual mode it
waits for the operator.

## Dashboard request contract — #135

The controller dashboard's per-device **Update** action is a
typed `agent.update` operation submitted through the selected device's `exec`
grant. Before dispatch, the dashboard and broker use fresh inventory and verify
the exact device, route, execution profile and reported identity, with the
endpoint enforcing the same grant. The request selects only the endpoint's
configured signed feed and pinned key. It cannot supply an arbitrary URL, file
path, key or command. ADB is unsupported; targets are native Windows/Linux and
Termux when its updater is configured.

The legacy path requires an online endpoint. An optional independent supervisor
connection also permits explicitly confirmed Linux stalled-agent recovery, as
described below. Neither path queues an update for an unreachable supervisor or
replays it after reconnect. The legacy terminal job acknowledgement accepts the request;
it does not mean the update finished. The durable supervisor attempt is linked
to that job ID and records one of `updated`, `up_to_date`, `failed` or `unknown`,
along with installed inventory/reconnect evidence where available. If the
dashboard loses its reply, it may recover the original job and attempt from
read-only retained history; it must never resend the update request. An absent
record is inconclusive, not proof of rejection.

The supervisor retains the existing signature, idle-work drain, terminal,
transfer and journal checks, synced rollback material, candidate quarantine,
reconnect verification and interrupted-transaction recovery gates described
below. The endpoint service briefly reconnects during replacement. The operating
system stays running. Legacy installations need a one-time independent manager
before their existing Update action can also upgrade the supervisor.

Installed browser replacement and reconnection were verified on Windows, Ubuntu
and an Android emulator at clean source `550c9ee`. See the
[31 October acceptance record](DASHBOARD_UPDATE_ACCEPTANCE_2026-10-31.md) for the
exact build, retained-job and artifact-hash observations, recovery evidence and
remaining limits.

## Trust and readiness

### Independent supervisor and stalled-agent recovery

With `supervisor_control: true`, the updater makes a separate authenticated
outbound connection to the existing broker device listener. It uses the same
enrollment certificate, CA, execution profile, update grant and pinned broker
identity. Only typed `agent.update` requests are accepted; this is not a second
command executor. Deploy a compatible broker before enabling this connection.
The broker reports updater reachability separately from endpoint availability.

Set `manual_only: true` to disable periodic installation and wait for an
operator request. This does not disable supervision or independent heartbeats.
The console submits one request when Update is clicked, with observed progress
and optional information controls. Request references survive reload; recovering
a lost reply never resubmits the operation. The installed version remains visible when
the command agent is offline. A powered-off or network-unreachable machine still
cannot receive an update.

Native Linux can additionally opt into `allow_stalled_recovery: true`. The
console permits a recovery update only when its independent updater
is fresh, the endpoint presence has been stale for at least 90 seconds, and
retained job/transfer evidence passes a read-only precheck. `recover: true` is an
explicit part of this typed request; normal updates never infer it. Recovery
freezes only the updater-owned endpoint, refuses live children, checks all
retained jobs are terminal with acknowledged sequences and valid request
digests, and refuses uncertain/incomplete transfers. After stopping that owned
process it repeats the journal check under the endpoint state lock. It never
deletes retained records to get under a limit. Signature, expiry, clean build,
rollback and matching-PID reconnection gates remain mandatory. Windows and
Termux currently retain the acknowledged idle-drain path; forced stalled-agent
recovery is not available on those platforms.

The broker retains independent update jobs and fences new command/session/file
work while an update is unresolved. The endpoint executor cannot complete or
replay these supervisor jobs. A lost supervisor connection records an unknown
outcome; the original authenticated attempt may reconcile it after reconnect.
The updater writes its consumption ledger before acting. An unknown attempt
continues to block work pending reconciliation or explicit operator diagnosis;
there is no automatic retry or automatic clearance of ambiguous history.

Recovery can repair a stalled process while its machine and updater are
reachable. It does not provide host reboot, wake, power-loss or network recovery.
Bootstrap of a missing or old updater remains a separate installation step.

The optional `progress` status contains only a fixed stage and bounded artifact
byte counts. It carries no paths, feeds, raw errors or job content. Upgraded
brokers preserve it; older brokers/agents may omit it and the UI then shows
indeterminate progress. Ready/terminal results remain authoritative. See
[Update experience](UPDATE_EXPERIENCE.md) for the design, research and continuity
limits. Staging already precedes drain; active work is never killed for a normal
update. New work pauses during replacement and the agent briefly reconnects.

A pinned Ed25519 public key admits the manifest, which must name
`component: "tendril-endpoint"`, a full `source_commit`, a strictly newer
version, expiry, and an artifact hash/size for the exact OS/architecture.
After verification the candidate must report that same version, commit and
platform with `source_known: true` and `modified: false`. Modified or
unidentified builds are not automatic release candidates. Private keys stay
with the publisher, never on endpoints or in Git.

Feeds may be an absolute local envelope path, HTTPS, or HTTP at an explicitly
private/loopback numeric address. Redirects and URLs containing credentials,
query strings or fragments are refused. No proxy is used. Private HTTP protects
artifact integrity through signatures, not confidentiality; use HTTPS where
artifact confidentiality is required. A signed manifest can be withheld by a
network attacker; there is no availability guarantee.

The endpoint disconnects only when no running/queued job, open terminal,
unfinished transfer, unacknowledged result or unknown execution outcome remains.
The nonce-bound readiness acknowledgement expires, so a failed updater cannot
leave it permanently disconnected. Work that races a transport disconnect still
uses the normal conservative delivery/recovery contract; it is never replayed
as execution automatically.

The updater saves a synced rollback copy and recovery journal before replacing
the idle child. A fresh Connected presence report must match the new PID,
version and source revision. The reconnect deadline is 60 seconds without
progress. While a large journal replays, fresh acknowledgements from the
authenticated broker extend that deadline as the count of distinct confirmed
records increases. Repeated acknowledgements and a stalled replay expire.
Endpoints without progress reporting retain the original 60-second deadline.
Failure restores the recorded
prior bytes and checks reconnection. A failed candidate is quarantined by hash.
An interrupted transaction is recovered on supervisor startup. Corrupt recovery
material fails closed. Recovery cannot repair a broken machine, invalid retained
credentials, a missing supervisor or an unavailable broker.

## Configuration and activation

Example (substitute canonical absolute paths for the selected host):

```json
{
  "binary": "/opt/tendril/tendril-endpoint",
  "endpoint_config": "/var/lib/tendril/endpoint.json",
  "state_dir": "/var/lib/tendril-updater",
  "feed": "https://updates.example.invalid/stable/release.json",
  "public_key": "/etc/tendril/update-signing.pub",
  "interval_seconds": 900
}
```

The endpoint config needs absolute `state_dir` and `presence_file`.
Updater state is separate and private. The updater runs under the same execution
identity as the endpoint and needs permission to replace the installed endpoint
binary. Protect configuration, trust pin, executable paths and their ancestors
against less-privileged writes. There are no operator credentials in this config.

Bootstrap an identified, clean endpoint with the drain/presence protocol before
enabling the supervisor. Older broker databases also require the explicit public
certificate migration in [Hardening](HARDENING.md); do not perform a binary-only
broker upgrade. An old installation does not become automatically updated just
because the repository contains this implementation.

- Windows: build through `scripts/build-windows.ps1`. The updater and endpoint
  use the GUI subsystem and silent process creation. After protecting the config
  and trust pin, `scripts/lab/enable-windows-auto-updates.ps1` verifies the exact
  running LocalSystem service action, preflights, drains and wraps
  `TendrilEndpoint`. It preserves the previous service action for recovery.
- Ubuntu: `scripts/lab/enable-linux-auto-updates.sh` supports the canonical root
  service, validates protected paths and an exact existing action, and installs
  a systemd drop-in. Other accounts/custom units require explicit reconciliation.
  Keep `KillMode=control-group` so a supervisor restart cannot leave its child.
- Android: build `tendril-updater` with `scripts/android/build-android.ps1`.
  In the enrolled Termux app, after stopping the old endpoint,
  `scripts/android/enable-auto-updates.sh` preserves and replaces the known
  launcher. Its existing Termux:Boot entry uses that launcher. Android battery
  management and force-stop restrictions still apply; this is not a native APK.

`tendril-updater -config <path> -check-config` checks the installed build and
trust inputs. `-prepare-restart` requests a bounded idle disconnect for an
explicit service-action change. Neither command installs a candidate.
The supervisor writes private `status.json` and endpoint logs in its state
directory. Verify actual remote execution and persisted file readback after
activation; a service's Running status alone is insufficient.

For uninstall or changing supervision, stop the verified supervisor and confirm
its child stopped before restoring the saved action/removing its drop-in.
Existing direct-endpoint helpers intentionally reject the changed action.
The supervisor's own upgrade is explicit and must preserve its recovery state.

## Publishing and evidence

Build from a clean checkout using a strictly increasing version. Keep one
immutable artifact filename per platform/version, create the manifest with the
binary SHA-256/size and actual build commit, then use `tendril update sign`
with the protected publisher key. Publish artifacts before atomically replacing
the envelope. Expired releases are not installed; a later release must have a
newer version, even if its source only changes a prerelease build.

`scripts/lab/automatic-update-drill.ps1` runs an isolated Windows broker and
endpoint, submits real work, verifies an automatic signed upgrade, then presents
a signed failing executable to verify restoration and reconnection. Its signing
key is disposable and must never become an installed trust pin. The intentionally
failing fixture is `tools/updatefailure`, not a product executable.

Unit checks cover rejected/tampered feeds, interrupted recovery, version ordering
and busy/uncertain endpoint drain refusal. Record each platform's actual executed
drill and installed acceptance separately; source builds and isolated drills are
not fleet deployment evidence.

## Complete installation releases

An independently registered installation manager can update the endpoint and its
service supervisor in one request. On a Windows controller the companion's
**Diagnostics → Update broker** action also works while the broker restarts.
Controller requests, device requests and their terminal receipts retain their
original identifiers. Completion requires the installed binaries, service
identity and a fresh connection to match the signed build. A failed activation
restores the previous component set and quarantines the failed artifact set.

Publish with `python scripts/publish-installation.py --version VERSION --go GO
--clang NDK_CLANG --key SIGNING_KEY --public-key PIN --feed DIRECTORY`. Use a
clean checkout and a private release directory outside the repository. The
publisher builds endpoint and updater artifacts for Windows, Linux and Android,
plus the Windows host. It verifies executable provenance and signed hashes
before switching a single manifest. For the private broker transport, publish
in the broker state directory's `releases` child. The controller uses the
absolute local `installation.json` path. Enrolled installation managers use
`broker://release/installation.json` over the existing mTLS device listener.

To promote assets from an existing signed release, download its manifest and
all referenced artifacts into one directory. On the publisher run
`python scripts/publish-installation.py --from-release DOWNLOAD --verifier TRUSTED_CLI --public-key PIN --feed DIRECTORY`.
Use the independently trusted CLI and release pin already held by the operator.
The importer verifies the complete target matrix, rejects a downgrade or
reused version with different bytes, and verifies the serving copies before
switching the manifest. The broker needs read access to the dedicated releases
directory and its files under its actual service identity. Grant the publisher
write access. New serving copies inherit that directory's Windows ACL.

An enabled device button confirms that the manager can receive a request.
Qualification also requires reading the signed feed and native artifacts as
the enrolled device. The retained update receipt and connected version establish
whether installation completed.

Existing endpoint-only supervisors retain their original signed endpoint feed.
Register the independent manager alongside them first, using a distinct private
state directory, a trusted release pin and locally configured service paths.
Enable its exact existing enrollment with `tendril installation-management
-config CLIENT -file GRANT`; the input specifies `device_id`, `route`, `profile`,
`expected_public_key_sha256` and `enabled`. The broker then requires this
manager for **Update**. Its absence is displayed as unavailable. An ADB bridge
has no independently installed native service to replace.

### Enabling console updates on an endpoint

Verify the complete publication with the trusted publisher CLI and its existing public key. Stage the signed `tendril-updater` for the endpoint's OS and architecture. Take its SHA-256 from the verified manifest. The pin digest below is the SHA-256 of the public key **file**, including its original encoding and newline.

| Installed endpoint | Provisioning entry point |
| --- | --- |
| Windows LocalSystem service | `scripts/lab/enable-windows-console-updates.ps1 -SignedUpdater IMAGE -UpdaterSHA256 HASH -PublicKey PIN -PinFileSHA256 PIN_HASH` |
| Direct root-owned Linux systemd service | `python3 scripts/lab/enable-linux-console-updates.py --endpoint BINARY --endpoint-config CONFIG --signed-updater IMAGE --updater-sha256 HASH --public-key PIN --pin-file-sha256 PIN_HASH` |
| Enrolled Termux service with its existing supervisor | `bash scripts/android/enable-console-updates.sh IMAGE HASH PIN_HASH` under the enrolled app UID. Use the companion helper from the same checkout for recovery. |

The Windows and Linux helpers wait for the original endpoint process to acknowledge an idle handoff before changing a direct service. Run the helper from an independent administrative session or one-shot installer task. A job running inside the endpoint it needs to drain cannot acknowledge its own completion.

For a new Windows service, the installer accepts the same four update arguments. For new Linux and Termux installations, prefix the normal installer arguments with `--console-updates IMAGE HASH PIN PIN_HASH`. Stage the platform scripts together. The operator grants installation management to the exact existing enrollment after the manager is running. Future releases use the same button and pinned publisher.

For a pre-deployment check, run a trusted updater that supports `-check-installation-feed -config MANAGER_CONFIG` under the service account. It verifies the signed manifest and fetches and checks both native artifacts. The check leaves the endpoint version and update history intact. The console records a terminal receipt when an operator applies an update.
