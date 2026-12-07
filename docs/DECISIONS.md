# Tendril decisions

Updated 28 October 2026. Accepted requirements define the product direction. The implemented MVP choices below follow native builds and real device evidence; the broader plan remains tracked separately.

## MVP implementation decisions

- Go 1.27.3 builds native Windows/Ubuntu commands; Android uses NDK r30/API 24 and cgo for its native DNS resolver. Dependencies and sums are pinned.
- The native Windows broker runs as LocalService and keeps SQLite on local disk. Endpoints use flushed atomic JSON journals; Android has no SQLite/cgo persistence dependency.
- The v0.1 gRPC stream carries typed JSON in protobuf BytesValue. The local client API is separate authenticated loopback HTTPS; MCP is stdio.
- The pilot has one protected local operator credential. Device/route enrollment fixes capability and execution-profile grants; multiple client roles are deferred.
- Final bounded stdout/stderr snapshots and small-file operations form the MVP. Live output streaming, conditional patches, large transfers and PTYs remain future work.
- Android enrollment uses a public CSR flow: private keys stay on each endpoint and bootstrap authorizations stay on the controller. A fresh Termux-written nonce read through selected USB ADB binds the two routes.
- ADB runs under the signed-in pairing account in its own supervised logon task. It does not inherit the broker service identity or copy pairing keys.
- Physical phone startup after force-stop/reboot is currently manual. Termux:Boot was blocked on the phone; protection was not disabled. Screen-off operation was observed, but this is not a full Doze or reboot guarantee.

See [MVP](MVP.md) for current limits and exact implemented fields. Historical proposed defaults below are superseded where this section is more specific.

| ID | Status | Decision and reason |
| --- | --- | --- |
| D001 | Accepted | A Windows controller hosts the broker. People, scripts and external harnesses use CLI/MCP to issue work and receive observations from conventional installed endpoints; no particular reasoning harness is required. |
| D002 | Accepted | Tendril is a tool-execution and observation layer. It adds no second reasoning agent or independent endpoint model. |
| D003 | Accepted | Windows, Ubuntu and Android are first-release targets. Android starts with Termux shell/files plus paired ADB for deeper operations. |
| D004 | Accepted | Administrative execution is intended when explicitly granted. Enforce device, capability and OS execution-profile authority; avoid repeated approval ceremonies inside authorized work. |
| D005 | Accepted | All project network exposure is private by default. Endpoint dial-out is separate from the additional paired ADB connection surface. |
| D006 | Accepted | Real workflows and persisted outcomes are the release evidence. A build or test total is not proof of working remote administration. |
| D007 | Accepted | The project has its own private GitHub repository. Source, contracts, issue tracking, milestone gates and development history are maintained together. |
| D008 | Proposed default | Use Go for broker, endpoint, CLI and MCP adapter, with shared versioned protocol definitions. Confirm Windows, Ubuntu and Termux toolchain compatibility in S1. |
| D009 | Proposed default | Use a native Windows broker service, local-disk SQLite metadata and file-based output/artifact storage. No WSL dependency on the controller. |
| D010 | Proposed default | Use one outbound gRPC control transport with mTLS. Keep local MCP on stdio and local client API on loopback. Defer fallback transports until a measured need exists. |
| D011 | Accepted | Persist request IDs, operation hashes and job state. Reconnection resends records/results; ambiguous outcomes never trigger automatic execution replay. |
| D012 | Accepted | Android Termux and ADB routes have separate status, authority and capability probes under an explicitly bound logical device. No silent privilege escalation between routes. |
| D013 | Accepted delivery requirement | Provide a Windows `.exe` wizard, simple supported Linux package and signed Android APK, with unattended deployment through the same installation engine. Current scripts and Android helper slices are partial delivery; see [product delivery](PRODUCT_DELIVERY.md). |
| D014 | Deferred | An open-source licence, public release, Android root/DPC support and additional orchestrators remain outside the current milestone commitments. Native Android delivery is now tracked by the separate Android roadmap; its runtime and lifecycle qualification are incomplete. |

## Decisions to settle with evidence

- S1: exact Go/dependency versions, Ubuntu versions and Android ABI/runtime baseline; measured memory and startup behaviour.
- Before installation: broker data directory/account, selected private bind address and unused port, initial pilot devices and recovery paths.
- S3: initial output/spool/retention/concurrency defaults based on small real jobs and failure probes.
- S4: Windows user-session helper implementation and platform-specific terminal behaviour.
- S5: release-signing custody, offline certificate renewal/re-enrollment behaviour, updater recovery mechanism and database migration compatibility.

Record an accepted revision here when implementation evidence changes a decision. Do not silently overwrite the intent in the architecture or code.
