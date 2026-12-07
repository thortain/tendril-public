# Recovery and lifecycle corrections

This change addresses independently reproduced failures found while reviewing the post-MVP updates. Related work: #7, #9, #10, #13, #14 and the presence rollout #67.

## Before upgrading an existing broker

Device authorization now pins the enrolled public key and enrollment generation, as well as device ID and route. Re-enrolling the same logical device/route supersedes its old stream and credential, including when the same key is reused. Renewal must match the active credential. A formerly valid certificate cannot regain access just because the same device ID is enrolled again.

Old databases have no public-key binding. They fail closed until an operator supplies the exact approved **public** device certificates through a one-time `legacy_device_certificates` array of absolute paths in `host.json`. Collect each selected active installation's public certificate through an already trusted route; do not export private keys. Stop accepting new work, preserve a backup, stage the new broker and migration inputs, then restart and verify those routes and original retained jobs. The migration verifies the CA/client usage, records the binding durably and clears the input list from `host.json`. Later starts do not depend on the input files. Missing/revoked identities are not automatically trusted; existing bindings are never overwritten by stale migration inputs. Keep this deliberate migration separate from a binary-only upgrade.

The broker also records dispatch intent durably **before** sending a job. On revocation, only work known never to have been issued becomes cancelled. Possibly delivered work, including older records without dispatch evidence, becomes `outcome_unknown`; it must not be replayed automatically.

## Backup and updates

Restore retains the CA and job history but rewrites `host.json` to the new absolute state directory and assigns a fresh `broker_id`. Shut down the previous authority before switching endpoints. Existing endpoints reject the changed broker ID until the operator deliberately enables `allow_broker_change`, verifies the restored authority and turns the override off again. A per-directory lock does not prevent two independent restored copies from running on different hosts.

Snapshot files and restored state receive private permissions, including Windows DACLs. Existing protected service-directory access is preserved; unrelated parent ACLs are not rewritten. Windows scheduled-snapshot installation creates/protects its destination before inspection. Windows update verification executes the already installed trusted verifier, never an executable supplied alongside the candidate staging bundle. Signed-gate parameters must be provided together.

## Retention and transfers

Unknown endpoint journal records are retained only after checking their authenticated device/route, request digest, schema and output bounds. Recovered history has a separate allowance of 1,000 records and 128 MiB of serialized data, independent of new-work admission. Reaching it refuses further adoption without acknowledging or deleting endpoint history; reconcile retention before reconnecting. Ordinary admission retains its own count and projected-memory limits.

Recovered records never enter dispatch. A nonterminal observation is exposed as `outcome_unknown` with `recovery_pending: true` until the endpoint supplies its later result; it is not a command to execute again. Pending recovery observations are not swept as completed history. Terminal recovery follows the usual age retention, within its separate count allowance.

If the same request ID was resubmitted after an older snapshot, reconciliation can replace the new queued placeholder only when the broker has durable evidence it was never issued. The original job ID becomes canonical; the placeholder ID remains a durable lookup alias. A different request digest or possibly issued duplicate fails with `RECOVERY_REQUEST_CONFLICT` for operator reconciliation. Neither case authorizes another execution. Alias cleanup follows removal of the canonical retained job; idempotency still lasts only while its record is retained.

Retention closes its SQLite query before deleting expired transfers, avoiding a deadlock with the single database connection. Transfer admission reserves an `opening` record before contacting the endpoint. The 20-transfer concurrency bound counts unfinished work; completed history no longer has a fixed record-count ceiling and is paged from SQLite. Existing retention expiry and physical storage limits still apply.

An endpoint keeps a bounded successful finalization receipt through the transfer's original expiry. Losing the final reply can therefore be recovered using the same transfer/request ID, including after endpoint restart. Broker and client paths accept that completed recovery without issuing a second mutation. Payload staging is released after completion. A crash or storage failure between filesystem placement and receipt persistence is still an ambiguous boundary; receipts do not make the filesystem and journal one atomic transaction.

Local downloads place the verified adjacent temporary file using an exclusive hard link. A destination created while the download is running is preserved and the operation fails with conflict. A filesystem without hard-link support fails safely and retains the partial file; it does not fall back to an overwrite-prone rename.

## Interactive sessions

Endpoint input and teardown share synchronization so late input cannot send to a closed channel. Windows cleanup drains the pseudo-console without blocking its output reader and releases all parent pipe handles. Broker output batching retains the final exit frame until it is delivered, even with a full output queue; recoverable input/resize warnings do not falsely close the shell. Idle cleanup runs periodically, sends a remote close, and retries when the stream queue is busy. Quiet output is returned promptly.

These changes preserve upstream explicit session close and native terminal/process containment work. Sessions remain live-only and are never replayed. Unix process groups and Windows Job Objects have their documented OS boundaries; deliberately detached/service-launched work is not universally contained. Native process tests, real filesystem checks and disposable mTLS broker tests support these corrections. Installation, upgrade recovery and real user workflows require their own evidence.
