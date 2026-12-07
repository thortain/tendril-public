# Console update and stalled-agent recovery acceptance

Related: #135 and #192. Tests used disposable state and enrollment, private
device listeners restricted to the fixture host, and loopback operator APIs.
No installed endpoint was used as the failure fixture. A subsequent installed
acceptance used an already-stalled endpoint, as described below. No host reboot
or power action was exercised.

## Windows browser flow

Clean source `241eae0b2cd5d85bb512c82b0971653e39b43656` was tested with an
actual browser and local broker, dashboard, updater and endpoint processes.
The installed baseline was clean version 0.1.5 at
`96765e110d7ed6c7755741d86b0db79c59cc718a`; the signed candidate was 0.1.8.
Opening the confirmation dialog caused no update. Confirming produced one
typed POST; the resulting job, supervisor attempt, installed hash, version and
commit matched. A second, already-current check deliberately lost its HTTP
reply. Read-only history recovery found the original attempt without another
POST. The fixture browser prohibited command, power, wake and unrelated action
dispatches. Desktop and narrow-screen renders had no browser errors.

## Linux stalled-agent recovery

Clean source `e3aea0c4e5b7413c3896e0fdb133e131e76ffd0d` was exercised through
`scripts/lab/supervisor-recovery-drill.py`, as an unprivileged user. The same
0.1.5 baseline completed a real command before the fixture seeded its journal
to 1,000 acknowledged terminal records. A further command reproduced the old
admission stall. The updater remained independently reachable and advertised
recovery only after the stale-presence and journal checks passed.

With a valid newer signed feed already present, manual-only mode left the old
endpoint bytes unchanged until an explicit `agent.update` with `recover: true`.
That request completed through the supervisor channel. The same enrollment
reconnected with the signed candidate's exact hash, version and commit. All
1,000 original request identities remained in the endpoint journal, the
pre-update result remained available, and a new command succeeded. The Linux
updater package tests also exercised refusing live child processes and resuming
the owned process after refusal.

The Windows native Go suite and vet passed. Focused tests covered mTLS target
binding, revocation, stale updater status, explicit recovery consent, duplicate
delivery, execution fences, late reconciliation, forged endpoint receipts and
refusal of unfinished, corrupt or unacknowledged retained work.

## Installed console recovery

The installed Windows desktop preview 0.1.0-preview.4 and broker 0.1.8 used clean
source `e3aea0c4e5b7413c3896e0fdb133e131e76ffd0d`. An existing native Linux 0.1.5
endpoint remained offline while its separately bootstrapped supervisor connected.
Manual-only mode left the endpoint binary unchanged until the operator requested
recovery from the desktop console.

The original console request reached `succeeded`. The same enrolled route
reconnected on 0.1.8 with the expected clean source commit and signed candidate
hash. The desktop displayed Online, the new version, independent updater
connectivity and successful installation with verified reconnection. A subsequent
native identity command and a bounded read-only verification command succeeded
through Tendril. The service was active, manual-only policy remained enabled,
and every original journal identity and request digest remained present.

Deployment identifiers, retained job IDs and raw operational evidence are kept
outside the repository. Hosted checks on this revision did not start because of
the account billing/spending restriction; local and installed acceptance do not
make those checks green.

## Limits

The disposable Linux recovery fixture invoked the typed broker API. The separate
installed acceptance above covered recovery from the Windows desktop console;
it does not establish fleet-wide acceptance. Stalled-agent recovery is currently
native Linux only; normal Windows/Termux updates still require an
acknowledged idle drain. No claim is made about reboot, power-loss, network-loss
recovery, signed Windows installers or unattended fleet rollout.
