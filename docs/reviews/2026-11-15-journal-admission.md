# Endpoint journal and availability review

Scope: source admission, journal recovery, broker replay/restore and availability
for issue #192. Operational identifiers and retained command output are excluded.

| Finding | Resolution | Evidence and remaining boundary |
| --- | --- | --- |
| Admission holds `runner.mu`, then capacity calls a method that locks it again | Reclamation uses the existing lock | Bounded regression failed before the change and passes afterward |
| Recent acknowledged history fills the result cap before age retention releases it | Atomically replace output with bounded replay receipts; preserve full-result caps | Count and byte pressure, restart, duplicates, conflicting IDs and exactly-one child invocation ledger |
| Removing unknown outcomes loses uncertainty | Exclude unknown/pending outcomes and unexpired update acceptances | Protected evidence, legacy loading, ack bounds, capacity exhaustion and write-failure checks |
| Restore may lack a full result that the endpoint has compacted | Authenticate and persist compact recovery in the existing receipt pool, including placeholder aliases | Same-request retry/replay and broker reopen; no new executable record |
| Listing an idle device refreshes its timestamp without traffic | Fresh inbound observation governs online/admission; expire silent streams | Real local mTLS stream, incomplete replay, silent expiry, unchanged last-seen and reconnection |

The full Windows Go suite, `go vet ./...` and dashboard JavaScript regressions
passed. The core suite also retains signed-manifest expiry/rejection checks;
this change does not relax update signatures, expiry or rollback policy.

The first hosted drill run exposed a stale S7c assertion: it aged an
`outcome_unknown` record without resolving it, then expected deletion. The drill
now requires its acknowledged unknown evidence to survive with the original aged
timestamp and one invocation. S6 still proves resolved acknowledged records are
reclaimed. Later count/byte pressure fixtures retain that unknown record and
separate normal admission from replayed recovery history, avoiding a reconnect
timing dependency. The initial failure is retained in the PR's CI history.

Receipts are a storage protocol extension, so broker-first rollout is required.
An endpoint holding receipts refuses an older broker; old endpoint binaries can
also refuse a larger mixed journal. Preserve state and use a compatible binary
when rolling back. No installed service, signing key, release manifest or external
monitoring configuration was changed by this source review. Host power-loss,
filesystem failure beyond atomic-write checks and physical Android lifecycle
qualification remain unverified. Hosted CI status belongs to the PR checks.
