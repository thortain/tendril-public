# Tendril protocol contract

Status: target v0 contract with an implemented MVP subset, 28 October 2026. [MVP](MVP.md) defines the actual wire/API fields, limits and recovery behaviour; `internal/protocol` is the executable schema. The endpoint stream carries typed JSON inside protobuf BytesValue over gRPC/mTLS. Examples below describe the broader target and must not be copied as current API payloads without checking the implemented types. Streaming chunks, offline queue opt-in, conditional patches, resumable transfer and certificate renewal remain planned.

## Surfaces and versioning

Optional management bootstrap (#204) registers `tendril.v0.Management` with
`Pair`, `Renew` and `Call` unary RPCs on the existing private device listener.
`Pair` requires a current endpoint certificate and a separate durable source
grant; `Call` and `Renew` require an independent management certificate. The
native principal is checked under the same registry lock as API admission.
The HTTP operator API remains loopback-only. See
[Management bootstrap](MANAGEMENT_BOOTSTRAP.md) for the authority and revocation
contract; an older broker returns gRPC Unimplemented. Endpoint protocol/version
and request-ID semantics are unchanged.

Implemented optional capability: the broker advertises `journal_receipts: true`
in `welcome`. Only then may an endpoint reclaim acknowledged output under journal
pressure. Its `record` retains the complete original request and digest, terminal
state, identity, sequence and timestamps, sets `history_pruned`, and supplies the
SHA-256 `result_digest` of the original state/identity/result snapshot. The compact
result has an explicit `RESULT_PRUNED` marker. The broker checks the request/route
binding and canonical summary, checks any retained original digest, and acknowledges
only persisted recovery. An existing full broker result is not downgraded by a
receipt; a missing/restored result is retained in the bounded non-executable receipt
pool with request-ID aliases. Unknown outcomes cannot become receipts.

An endpoint with receipts refuses a broker that omits this capability. An endpoint
without receipts may use an older broker but refuses new work at protected capacity;
it never deletes current replay identities to make that broker work. Roll out the
broker first and retain journals during upgrades or rollback.

Availability is an observation: replay must finish and authenticated endpoint
traffic must be no older than 90 seconds. Valid incoming traffic refreshes
`last_seen`; API reads, dispatch attempts and disconnect detection do not.

- **Endpoint transport:** endpoint-initiated bidirectional gRPC stream over mutual TLS. After enrollment, the authenticated certificate binds to one immutable device ID. Capabilities are observations, not permissions.
- **Local client API:** authenticated HTTPS on explicit loopback bindings, used by both CLI and MCP. The API must reject unauthenticated requests even on localhost and must not expose permissive browser CORS access.
- **MCP:** local stdio adapter for the existing controller-side agent session. It translates tool operations into the same client API and preserves request/job IDs and structured errors.
- **ADB:** a broker-side route adapter with its own execution context and pairing state. It follows the same request/result semantics, while making weaker or different platform guarantees explicit.

Negotiate protocol major/minor versions and named capabilities during connection. Reject an incompatible major version. A new optional field/capability may be added within a major version; unknown capability requests fail explicitly. Do not silently translate an unsupported operation into an arbitrary shell command.

## Identifiers and request envelope

| Field | Meaning |
| --- | --- |
| `device_id` | Immutable enrolled identity, independent of display name/IP address |
| `route_id` | Explicit route such as `native`, `termux` or `adb`; scoped to the device |
| `execution_profile_id` | Operator-configured profile binding route, allowed capability and OS identity |
| `request_id` | Client-generated unique identifier for one intended operation |
| `job_id` | Broker-generated durable identifier for an accepted operation |
| `connection_epoch` | Broker-issued generation for the active authenticated stream; fences stale streams |
| `record_seq` | Monotonic sequence number for retained job records |
| `output_seq` | Monotonic sequence number for captured output chunks within one job |
| `artifact_id` | Broker handle for protected content with explicit size, digest and retention |

A submission includes the intended device, route and execution profile. A caller may not omit them and rely on the last device used by another tool call. The broker identifies the principal from authentication, not from a self-declared JSON field.

```json
{
  "protocol_version": "0.1",
  "request_id": "example-request-001",
  "device_id": "example-device-ubuntu",
  "route_id": "native",
  "execution_profile_id": "configured-admin",
  "operation": "exec.start",
  "cwd": "/var/tmp/tendril-demo",
  "payload": {
    "mode": "argv",
    "executable": "/usr/bin/printf",
    "argv": ["%s\\n", "hello from tendril"]
  },
  "offline_policy": "reject",
  "timeout_ms": 30000
}
```

IDs in examples are placeholders; production IDs are opaque generated values. Absolute paths are interpreted on the selected endpoint. The example timeout is illustrative, not a default.

Support `argv` for executable-plus-argument operations and `script` for an explicitly selected interpreter plus original script bytes/artifact. Do not pass argument arrays through an extra shell. Shell scripts retain their native syntax and byte encoding; specify interpreter flags and encoding rather than guessing that all content is UTF-8. Environment overrides and permitted secret references are distinct fields. Never place a resolved secret in audit metadata or diagnostic command-line output.

The broker computes a versioned canonical request digest over all semantically relevant fields, including target, route, profile, content hashes, environment specification, deadline and output policy. Reusing `(principal_id, request_id)` with the same digest returns the existing job. A different digest returns `REQUEST_ID_CONFLICT`.

## Connection and dispatch

1. Endpoint authenticates, sends protocol support, device metadata, boot/session identity, execution profiles and capability observations.
2. Broker binds the certificate to the stored device identity and establishes one active `connection_epoch`. Replacing a stream invalidates older stream commands and acknowledgements.
3. Both sides reconcile their retained job records before new dispatch. The endpoint must use a local single-runner lock and durable ledger; transport fencing alone does not prevent two local runners.
4. Broker persists an authorized request and its digest before acknowledging submission or attempting dispatch.
5. Endpoint verifies device/profile/capability and expiry, records acceptance durably, then acknowledges. Repeated dispatch of the same job/digest returns existing state.
6. Endpoint executes only according to the durable transition rules below. Status/output are independently acknowledged after broker persistence.

Grants are evaluated at submission and again at dispatch, including for queued work. Permission revoked while a request was queued prevents its start. Broker absence does not invent permission for new autonomous endpoint tasks.

Wall-clock timestamps are for audit and expiry. Running timeout measurement uses a monotonic clock. Enrollment/connection detects materially skewed clocks; expired or unverifiable dispatch deadlines fail closed instead of running unexpectedly late.

## Job states and the launch boundary

| State | Durable meaning |
| --- | --- |
| `queued` | Broker accepted the request; endpoint has not durably accepted it |
| `accepted` | Endpoint recorded the request and digest; no durable launch intent exists yet |
| `starting` | Endpoint durably recorded intent to launch, before invoking the OS |
| `running` | Endpoint observed a process/runner and recorded its identity |
| `succeeded` | Operation finished and its success condition/exit result was observed |
| `failed` | Failure was observed; include native error/exit information and whether partial effects are possible |
| `cancelled` | Request was prevented from starting, or the required process termination was observed after cancellation |
| `timed_out` | Deadline triggered termination and the required termination was observed |
| `expired` | A queued/accepted job exceeded its start deadline and never crossed the launch boundary |
| `outcome_unknown` | Evidence cannot establish execution, completion or termination reliably |

`cancellation_requested` is an orthogonal flag/event, not proof of termination. Device reachability is also orthogonal: a disconnected job is not automatically failed.

Normal execution is `queued -> accepted -> starting -> running -> succeeded|failed`. A runner may observe an immediate exit between launch and its first running update, but it still records the launch boundary. Before invoking the OS, the `starting` transition must be committed and flushed according to the platform storage guarantee.

After recovery, a durable `accepted` record can proceed only when the implementation proves no launch intent was committed. A recovered `starting` or `running` record must inspect a verified surviving runner or report `outcome_unknown`; it must not spawn the command again. PID alone is insufficient because it can be reused. Preserve boot identity plus process creation identity or equivalent runner ownership evidence.

Exactly-once arbitrary side effects are not promised. For example, a process may change a file and crash before recording success. Reconnection replays records and output, not execution. A later inspection can establish the real-world result; preserve the original uncertain outcome and attach evidence rather than rewriting history as if it were known at completion time.

Deduplication receipts outlive full-output retention under broker storage pressure (implemented by #188). Receipts retain original job/request IDs, the original request digest, terminal outcome and endpoint record digest. An identical client retry returns the original ID with `history_pruned` / `RESULT_PRUNED`; a conflicting payload is rejected. Endpoint record replay validates the stored digest without rebuilding pruned output. Receipt expiry uses the existing observation-based retention window; receipt storage is bounded and fails closed when full. An old dispatched envelope carries an expiry and cannot restart merely because its output expired. Indefinite deduplication of deliberately resubmitted client IDs is not promised without retained records: define and publish the minimum deduplication retention before release, prohibit intentional ID reuse, and require reconciliation after any database restore.

## Execution identity and result envelope

```json
{
  "job_id": "example-job-001",
  "request_id": "example-request-001",
  "device_id": "example-device-ubuntu",
  "route_id": "native",
  "state": "succeeded",
  "execution": {
    "profile_id": "configured-admin",
    "account": "root",
    "uid": 0,
    "elevated": true,
    "cwd": "/var/tmp/tendril-demo"
  },
  "result": {"exit_code": 0},
  "output": {
    "preview": "hello from tendril\n",
    "encoding": "utf-8",
    "truncated": false,
    "retained": true,
    "next_cursor": null
  }
}
```

Report observed OS identity, privilege and session identifiers appropriate to the platform. A profile name such as `configured-admin` does not establish actual elevation. Native command exit code zero establishes command completion only; task-specific effects may require subsequent inspection.

Avoid success-shaped placeholder values when a field is unavailable. Distinguish `unknown`, `unsupported`, `not_applicable` and an observed negative value. ADB and Termux results always identify their selected route.

## Output, waits and cancellation

- Capture output as raw bytes with channel (`stdout`, `stderr` or terminal), sequence, offset and capture timestamp. Preserve decoding metadata separately. Do not force binary or legacy-encoded output through UTF-8.
- The broker acknowledges only output durably stored. Replayed `(job_id, output_seq)` is deduplicated; mismatched content for an existing sequence is a protocol error.
- A cursor is opaque and access-controlled. Retrieval specifies a byte budget; return bounded records, loss/truncation metadata and a next cursor.
- A wait operation has its own bounded wait timeout. It does not extend or cancel the job. Return current state and a continuation handle when the wait expires.
- Every job declares output/retention limits and an overflow policy. Initial supported policies should be `cancel_on_limit` or `discard_excess_with_gap`; neither may silently imply complete retained output. Continue draining pipes safely while enforcing the selected policy.
- Cancellation is idempotent by job ID and request ID. If offline, record pending cancellation and its uncertainty; do not report `cancelled`. On reconnection reconcile state before attempting cancellation.
- Termination uses the selected runner's verified process ownership, graceful-stop policy and force-stop escalation. Report the implemented descendant scope. A child that escaped supervision prevents claims that the entire work was terminated.
- An observed completed job stays completed if cancellation arrived too late. A cancellation/timeout with unconfirmed termination results in `outcome_unknown` plus the triggering event.

Terminal input has its own operation ID and byte sequence. Do not replay ambiguous stdin writes after a crash: input may have been consumed before acknowledgement. Exactly-once arbitrary interactive input is not promised.

## File operations and transfers

| Operation | Required contract |
| --- | --- |
| `files.list/stat/read` | Explicit path/context, bounded pagination or byte ranges, native errors and content/version metadata |
| `files.write/patch` | Expected existing digest or explicit create-only/replace mode; return conflict on mismatch |
| `files.move/delete` | Explicit paths and observed object identity; destructive recursion must be explicit |
| `transfer.begin/chunk/finish` | Target, total size, digest, bounded chunks, resumable offsets and explicit finalization |
| `artifacts.get` | Authorized handle, size/digest, retention state and bounded retrieval |

Check expected-content preconditions as close as possible to mutation. A read-hash followed by an unlocked overwrite is not a safe compare-and-swap. Use platform-appropriate locking/atomic replacement where supported; disclose weaker filesystem semantics rather than promising universal atomicity. Preserve intended metadata deliberately and report failures; do not assume an atomic file rename also guarantees preservation of ACLs or ownership.

Transfers write to a private temporary object. Resume only when transfer identity, target, size and digest still match. Verify final length and cryptographic digest before explicit placement at the requested destination, with a destination precondition and the same job deduplication rules. Interrupted transfer does not imply a complete destination file. Cross-device transfer is broker-mediated initially; endpoints do not need to trust or listen to each other.

Symlinks/reparse points and restricted path grants need platform-specific race-resistant handling. Return `UNSUPPORTED_GUARANTEE` if the implementation cannot uphold a requested restriction. Do not claim path confinement for a profile that can execute unrestricted shell commands.

## Enrollment and credentials

1. Operator creates a short-lived, single-use enrollment authorization scoped to the intended device/profile through the authenticated local API.
2. Endpoint generates its key locally and receives the trusted broker identity/fingerprint through an operator-controlled installation channel. Trust-on-first-use from an arbitrary remote response is insufficient.
3. Bootstrap TLS authenticates the broker. Endpoint submits its enrollment authorization and certificate request without putting the secret in command arguments or routine logs.
4. Broker atomically consumes the authorization, allocates the immutable device ID and binds the public key/certificate. An ambiguous enrollment retry must recover that binding through the same key and transaction; it must not create duplicate devices or consume a second authorization blindly.
5. Endpoint connects with mTLS. Grants remain separate from certificate identity. Protected OS storage/file ACLs safeguard keys and local client credentials.

Renew certificates while the current authenticated identity remains valid. Renewal proves possession of the current and replacement keys, preserves device identity and uses a bounded overlap period. Certificate lifetime, renewal window and overlap are provisional configuration values to be decided with offline-phone behaviour in mind.

An expired credential does not receive an unauthenticated renewal exception. Recover through explicit re-enrollment to the existing device record after operator verification. Never silently create a new identity because a phone was offline.

Revocation takes effect in the broker authorization store, blocks future dispatch and reconnects, and closes active streams. The broker checks revocation when accepting connections and authorizing operations, rather than waiting only for certificate expiry. Running endpoint processes may continue when connectivity is lost; revocation does not itself prove remote termination. Preserve affected jobs as unresolved until evidence is available.

Broker/CA key rotation and restoring older backups require an explicit reconciliation procedure. Retained endpoint ledgers and expiries remain execution safeguards. Do not dispatch restored pending work until its history and current authorization are established.

## Errors and observability

Return stable error codes with bounded context, native error data where appropriate, and a retry classification. Suggested categories are `DEVICE_OFFLINE`, `PERMISSION_DENIED`, `PROFILE_UNAVAILABLE`, `CAPABILITY_UNSUPPORTED`, `REQUEST_ID_CONFLICT`, `FILE_CONFLICT`, `DEADLINE_EXPIRED`, `RESOURCE_LIMIT`, `OUTPUT_LOST`, `PROTOCOL_MISMATCH`, `UNSUPPORTED_GUARANTEE` and `OUTCOME_UNKNOWN`.

Transport retryability is distinct from operation replay safety. A transient network error can justify querying the same request/job ID; it does not authorize a new execution request. An error must never contain a secret value or a fabricated claim that rollback occurred.

Record audit metadata for request origin, target, profile, payload digest, authorization decision, state transitions and outcome. Keep script bodies and captured output in separately protected retained records. Explicitly surface missing evidence, truncated output, expired artifacts and unverified termination.

Implementation issues must resolve wire definitions, storage transaction boundaries, crash recovery and numeric resource defaults against this contract. Changes to a promised behaviour require updating this document and its affected acceptance criteria, not merely altering a client response.

## Implemented responsive job extension (#124)

The MVP retains changing bounded output in the existing monotonic job snapshots,
not a new chunk channel. Optional `accepted_at`, `started_at`, `finished_at`,
`expires` and `timeout_ms` metadata appears in job history; execution timestamps
also appear in full jobs. Older records can omit the fields. These do not enter
the request digest or permit replay. One read-only file lane may overlap the
ordered command/write lane; callers must await mutations before dependent reads.
The broader chunk protocol above remains a design target.
