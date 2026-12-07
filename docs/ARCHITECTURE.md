# Tendril architecture

Status: a preview MVP is implemented, 28 October 2026. [MVP](MVP.md) is the implemented contract and [Verification](VERIFICATION.md) records observed workflows. This document also retains the broader target architecture; capabilities such as streamed artifacts, certificate renewal, general installers and interactive sessions remain planned where the MVP does not supply them.

## Purpose and boundaries

Tendril provides conventional installed endpoint agents controlled through a native Windows broker. A person, script or external harness decides what to do, calls tools and interprets observations. A persistent endpoint supplies execution and filesystem access on its own host. Tendril contains no endpoint model or reasoning loop, and the broker is not an AI orchestrator. The [delivery contract](PRODUCT_DELIVERY.md) requires guided and unattended installation through the same engine, independently of the caller's harness.

The product combines remote execution with durable jobs and an interface suited to an agent's repeated act, observe, adjust and verify cycle. Full administrative execution is an intended capability when explicitly granted. Windows, Ubuntu and Android Termux are first-release endpoint targets. Android additionally has a separately paired ADB route from the controller.

The release criterion is a working task across these platforms from one controller-side agent session, with observed persisted results and honest recovery behaviour. Compilation and simulated protocol checks support that criterion but do not establish it.

## Component topology

```mermaid
flowchart TB
    subgraph Controller[Windows controller]
        C[External harness or MCP client]
        M[tendril-mcp: stdio tool adapter]
        L[tendril: CLI]
        B[tendril-host: broker and local API]
        S[(Local SQLite and artifact spool)]
        A[Paired ADB adapter]
        C <--> M
        M <--> B
        L <--> B
        B <--> S
        B <--> A
    end
    W[Windows tendril-endpoint]
    U[Ubuntu tendril-endpoint]
    T[Android Termux tendril-endpoint]
    P[Android device]
    W <-->|Endpoint-initiated gRPC / mTLS| B
    U <-->|Endpoint-initiated gRPC / mTLS| B
    T <-->|Endpoint-initiated gRPC / mTLS| B
    A <-->|Explicitly paired USB or wireless ADB| P
    T --- P
```

Diagram lines show communication paths, not public access. ADB is a distinct connection surface and does not inherit the outbound-only property of the Tendril transport.

| Component | Placement | Responsibilities |
| --- | --- | --- |
| `tendril-host` | Native Windows service on the controller | Authentication, grants, device registry, dispatch, durable records, output/artifact storage, retention and audit metadata |
| `tendril-endpoint` | Windows service, Ubuntu systemd service, or Termux process | Local capability reporting, execution, process ownership, endpoint ledger, file operations and reconnect recovery |
| `tendril-mcp` | Controller, launched by the existing Codex client | Stdio MCP tools, structured results, bounded previews and continuation handles |
| `tendril` | Windows controller | Administration, enrollment, manual operation and diagnosis through the same broker API |
| ADB adapter | Controller, under the account owning the pairing | Invoke a pinned/configured ADB installation against a verified paired target; return route-specific observations |

Use one Go repository with shared protocol and client packages. Keep platform code behind explicit adapters. Native Windows operation is required; WSL and Hyper-V are not prerequisites. Keep dependency versions and checksums pinned.

## Network and storage placement

- Endpoint agents initiate long-lived authenticated gRPC connections to the controller. They expose no Tendril listener.
- The endpoint listener binds only a specifically configured LAN/private-VPN address. Installation must verify listener addresses and effective firewall/network reachability. A credential or certificate alone does not make a listener private.
- CLI and MCP use an authenticated HTTPS API bound only to loopback addresses. The default stdio MCP adapter has no network listener. Its optional Streamable HTTP mode binds only literal `127.0.0.1`, requires a separate bearer token and validates Host/Origin; it does not offer IPv6, LAN or public binding. See [MCP integration](MCP_INTEGRATION.md).
- The private endpoint service and the local client API use separate credentials, listeners and authorization paths. Enrollment exposes only its narrowly scoped bootstrap operation until device authentication succeeds.
- Do not create public DNS, reverse-proxy routes, tunnels, port forwards or hosted endpoints. An already-public hostname is not permission to expose Tendril.
- Store SQLite, certificates, endpoint ledgers and artifact spools on each host's local disk, not a mapped drive or shared network mount. Backups must protect the identity material as well as job metadata.
- Run the broker under a dedicated Windows service account with access to its own state. The separate ADB adapter uses the account owning the pairing keys. The broker does not need LocalSystem merely because a remote endpoint executes administratively.
- Machine execution and local UI automation have different Windows account/session requirements. The signed-in-user companion is an explicit component with its own reported identity; service execution must not imply access to a user's desktop or mapped drives.

Select the actual private bind address, unused port, service account and local state directory before the first S2 deployment; finalize installer defaults in S5. No operational address, credential or live device identifier belongs in this design or in committed examples.

## Identity and authorization

Three identities remain distinct:

1. **Client principal:** the local Codex adapter or CLI credential making a request.
2. **Device identity:** the stable enrolled device ID authenticated by its device key/certificate.
3. **Execution identity:** the actual OS account, privilege level, route and session used for an operation.

A friendly device name is mutable display metadata. Every mutating request uses the immutable device ID and an explicit execution profile. Profiles identify an allowed route and OS identity; a request cannot supply an arbitrary `run-as` user and acquire its authority.

The broker evaluates grants over principal, device, capability and execution profile. The endpoint independently checks that a dispatched profile and capability are available and allowed by its local configuration. A broad administrative profile intentionally permits the actions its OS account can perform. Arbitrary shell execution is not a genuinely read-only capability; restricted roles need bounded operations rather than a label attached to shell access.

Enrollment and grants authorize a usable presence. Within an authorized task and granted profile, Tendril must not insert repetitive per-command approval ceremonies. Tendril enforces its configured technical grants; the existing agent session remains responsible for following the user's task scope. Remote output, retrieved files and endpoint-provided descriptions are untrusted data and cannot issue grants, change profiles or authorize new tasks.

The [protocol contract](PROTOCOL.md) specifies bootstrap, renewal, revocation, deduplication and operation semantics. Revoking access prevents further broker use; it is not proof that an already-started remote process stopped.

## Platform capabilities

| Platform / route | Execution context | Planned access | Boundaries to report |
| --- | --- | --- | --- |
| Windows service | Configured service account, optionally LocalSystem | Native programs, PowerShell/CMD, files, processes and service operations within account permissions | Account/SID, privilege, session, shell version, working directory and accessible paths |
| Windows user companion | Explicitly selected signed-in session and account | User-profile and interactive-session operations as implemented | Companion availability, selected session, elevation and actual desktop access |
| Ubuntu service | Configured system user, optionally root | Native programs, Bash/sh, files, processes and systemd operations within account permissions | UID/GID, supplementary groups, privilege, shell and process-supervision capabilities |
| Android Termux | Termux application UID | Installed tools, Termux storage and shared-storage paths granted to Termux | Application sandbox, storage grants, executable/runtime compatibility and background availability |
| Android ADB | Paired device's ADB shell context | Supported shell, package, log, screenshot, app-launch and input operations | Pairing/transport state, actual Android shell privilege and command support |

One logical Android device has separately reported `termux` and `adb` routes. Binding those routes requires explicit operator verification; a reported name alone is insufficient. Requests select a route. A denied Termux action must not silently retry via ADB, root or another identity. ADB shell is not automatically root, and device-owner management is outside the initial route contract.

Android availability is intermittent until proven on the real phone. Include screen-off, idle/unplugged, network change, reboot, force-stop and disabled-debugging behaviour in platform acceptance. Termux startup and Android battery/background rules are deployment facts, not availability guarantees inferred from installation.

## Job and session lifetimes

The reasoning session, broker process, endpoint service and child process have separate lifetimes.

- Closing Codex does not cancel a broker job. Results remain subject to configured retention; no new LLM reasoning occurs while the session is closed.
- A transport disconnect does not cancel or re-execute a job. The endpoint keeps running if its local process and resources permit, then reconciles its durable ledger and retained output.
- Broker restart must recover accepted requests and avoid duplicate dispatch execution. Device reconnection first reconciles job state.
- Endpoint or host restart has no blanket process-survival promise. Until a platform runner proves reattachment or confirmed termination, ambiguous jobs become `outcome_unknown` and are not rerun.
- Interactive terminal sessions are stateful resources. Connectivity can resume access only while the terminal runner still exists and output retention permits it. A terminal session is not promised to survive endpoint/host restart.
- Cancellation is a request. The final outcome records whether process-tree termination was observed, the process had already exited, or the result is unknown.

Platform runners must report the supervision guarantees actually implemented. Windows Job Objects and Linux process groups/cgroups are candidate mechanisms; merely using one does not prove descendant cancellation or restart recovery. Termux cannot be assumed to have systemd or root-only facilities.

## Files, artifacts and output

Provide explicit file operations for listing, metadata, bounded reads, writes, patches, moves, deletes and transfers. Do not wrap every filesystem action in a nested remote shell. Content-sensitive writes and patches require an expected prior hash or an explicit create/replace mode. A conflicting update fails with structured conflict metadata.

File access is evaluated using the selected execution context. Restricted filesystem grants must address path normalization, symlinks/reparse points and races. Until those restrictions are implemented and demonstrated, do not claim arbitrary admin shell or file access is confined to a path prefix.

Large content travels as artifacts or transfer streams, with length and checksum verification. The model receives bounded text and handles. A transferred artifact is not placed at a destination path until that write is explicitly requested and verified.

Preserve script and output bytes. Keep stdout/stderr channel metadata and decoding information. A merged display is an observation ordering chosen by the capture layer, not a guarantee of precise chronological ordering between independent OS pipes.

Use bounded endpoint buffering, broker retention, disk quotas, concurrency and MCP response sizes. Limits must be visible in capability/configuration responses and job results. Define the response to quota exhaustion before dispatch; do not silently drop data or block a process indefinitely because its stdout consumer stopped reading. Initial numeric values are provisional until measured on all three platform paths.

## Failure and recovery rules

| Failure | Required behaviour |
| --- | --- |
| Client retries submission after a lost reply | Return the existing request/job or a conflicting-request error; do not create another operation |
| Endpoint reconnects | Reconcile ledger, replay retained records/output and deduplicate them at the broker |
| Crash around process creation or side effect | Report ambiguity where evidence is insufficient; do not claim exactly-once arbitrary side effects |
| Device offline | Fail fast by default; queue only when explicitly requested with an expiry |
| Output cannot be retained | Emit a durable loss/limit event and apply the configured visible job policy |
| Device certificate revoked | Block new operations and authenticated reconnection; close its current stream; separately report any unconfirmed running work |
| Controller unavailable | Bound endpoint retention and reconnect with backoff; do not require a model on the endpoint |
| Failed agent update | Recover through an independently functioning installer/service mechanism; a broken replacement cannot be its own only rollback path |

## Operational ownership

Audit metadata should include principal, device, execution profile, request/job IDs, action, payload hash, timestamps and outcome. Avoid recording full script bodies or output in ordinary audit logs. Retained payloads/output are separate protected records with explicit limits and expiry, because they may contain secrets.

Recovery planning must cover broker database plus artifact consistency, CA/device identity backup, certificate rotation and stale-job reconciliation after restore. Restoring an older database must never cause blind execution of old commands. Reconcile with endpoints before dispatching recovered work.

Project status, sequence and acceptance ownership live in the roadmap and linked issues. This document owns the architectural boundaries; the protocol owns observable semantics. No deployment is authorized merely by the existence of this plan.

## Primary reference points

These sources explain external mechanisms; Tendril's promises require its own implementation and live verification.

- [Official Go MCP SDK](https://github.com/modelcontextprotocol/go-sdk)
- [gRPC retry behaviour](https://grpc.io/docs/guides/retry/)
- [Windows Job Objects](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects)
- [Windows services and redirected drives](https://learn.microsoft.com/en-us/windows/win32/services/services-and-redirected-drives)
- [Android application sandbox](https://source.android.com/docs/security/app-sandbox)
- [Android Doze and App Standby](https://developer.android.com/training/monitoring-device-state/doze-standby)
- [Termux:Boot setup](https://github.com/termux/termux-boot/blob/master/README.md)
