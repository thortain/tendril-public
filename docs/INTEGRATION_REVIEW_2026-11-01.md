# Reliability and feature integration — 1 November 2026

> Historical record: earlier issue numbers refer to prior development and are not links to a current public tracker.

Inputs: feature stack `fe3b64a84959e9934f59d7aa0da43b67e43ab484` and main
`0c89439c3d50aa679bf59b5635c06171a99db5cc`. Original commits are retained.
The input stack comprises #70, #119, #120, #121, #123, #126, #127, #132,
#134, #136, #138, #140 and #142. PR #174 merged this integration as `b2cb27bb35080208c55aed32583cdb300696dbce`;
all original heads are ancestors of main and the older queue is accounted for.

## Behavior

- Broker readiness requires the configured private device and loopback API
  listeners. A partial bind is released on failure. Private interface absence
  retries the same address for up to 20 seconds; invalid/occupied configuration
  fails with a retained native reason, never a wider listener.
- Windows SCM startup/stop checkpoints remain responsive. Clean operator stop
  returns success. Install/update enables and reads back non-crash failure
  recovery without replacing existing action delays. Failure logs rotate at
  64 KiB, keeping one backup. Future-boot acceptance is not implied by readback.
- Terminal close is an idempotent request pending endpoint completion, retained
  across a busy outbound queue. Endpoint completion also retains its slot until
  its final observation is queued or the owning stream ends; output congestion
  cannot discard that completion after a timeout. A periodic sweep closes idle sessions. Closing
  remains visible; earlier buffered output and final reasons drain in order.
  Linux cleanup includes foreground/background groups in the same PTY session;
  Windows retains Job Object containment. Deliberate Unix detachment is excluded.
- Shared-file resolutions preserve explicit restored-broker authority selection,
  credential-generation binding, queued-job ambiguity, dashboard state and quiet
  Windows packages. CI retains all existing drills plus Android companion builds.
- Retention guidance distinguishes broker deduplication from endpoint replay;
  expiry of one store alone does not establish safe re-execution.

## Evidence and remaining gates

The combined Windows Go suite and vet completed, including native ConPTY checks.
Dashboard state/navigation checks completed. These are development evidence,
not proof of installed platform rollout or GUI acceptance.

The disposable native SCM rehearsal completed on Windows: a busy API refused
startup and retained its native error, the partial device listener was released,
SCM automatically recovered after the port was released, both listener addresses
and authenticated discovery were verified, and operator stop stayed stopped.
The fixture service was removed; the installed broker remained running throughout.

Hosted run 41282292783
completed on `a94ff850cb560d0518bad329d9195556f7304e3a`: native Windows/Linux,
focused Linux concurrency checks, packaging and the real lab drills, including
PTY idle cleanup of recorded shell/background PIDs, CLI loss reporting, restore,
retention and interrupted transfers. A concurrent Windows run timed out before
its test shell reported a child, before close was requested. The fixture now
separates startup from cleanup deadlines, records output on failure and requires
observed completion even when close dispatch itself returns asynchronously.
The affected real ConPTY checks completed locally after this change.

Final code head `7a3b1bbb1f6bd0d13f8d8d61f8cf2ece58f519c9` completed both
hosted runs 41283010074
and 41283014276.
That includes the final endpoint completion-congestion fix. The installed
controller was upgraded to clean version 0.1.6 from merged `b2cb27b`. Protected
configuration/identity files, credential bindings, existing job identities/states,
database integrity, listener ownership and recovery settings were verified;
both previously online native routes reconnected. A pre-upgrade job remained
readable and new Windows/Linux read-only commands succeeded with independent
result lookup. The first attempt rolled back on a private verification-helper
comparison bug; correcting and independently checking that helper preceded the
successful second attempt. #153
records the scoped receipt. Production endpoint binaries/capabilities were not
changed, so terminal endpoint cleanup remains source/native-fixture evidence. No host reboot or physical Android work is
part of this change. Existing Android Doze/boot, full desktop sign-in and broader
receiving-harness acceptance remain separate issues.
