# Tendril

<img src="assets/brand/tendril-256.png" alt="Tendril logo" width="128" />

Tendril installs conventional software agents on Windows, Linux and Android devices. Endpoints provide native execution, file access and durable job observations; they contain no AI model or reasoning loop. A broker, CLI and MCP interface let people, scripts or external harnesses such as Codex and OpenClaw operate them.

See the [installed-agent delivery contract](docs/PRODUCT_DELIVERY.md) for the
Windows setup wizard, Linux package, Android APK and unattended deployment
requirements. Native endpoints and integration interfaces exist; the complete
installer delivery is still in progress.

The intended experience combines PsExec-style reach, RMM-style persistence and tools designed for an agent to complete and verify work across devices.

**Connect another agent:** give it [handover.md](handover.md). It contains the controller-side MCP launch contract, Codex/OpenClaw/custom-harness integration paths, a read-only connection check and durable-job recovery rules. The [developer handover](docs/HANDOVER.md) is for maintaining Tendril itself.

Current source can generate a local receiving-agent bundle with
`tendril-mcp -config <existing-client.json> -export-integration <new-directory>`.
It includes the handover and harness-specific snippets without copying secrets
or changing settings. See [MCP integration](docs/MCP_INTEGRATION.md) for stdio,
optional authenticated loopback Streamable HTTP, and acceptance limits.

## Project status

**Preview:** Tendril has been exercised on Windows, Ubuntu and an Android phone. The native Windows broker, endpoints, CLI, stdio MCP adapter and public-CSR enrollment helper are implemented. The verification record describes what was checked and the remaining limits; it is not a production-readiness claim.

Start with the [implemented MVP contract](docs/MVP.md), [operating guide](docs/OPERATIONS.md) and [verification record](docs/VERIFICATION.md). These distinguish observed behaviour from the broader roadmap. The localhost dashboard has been exercised with browser execution, phone file write/readback and cancellation. See [Dashboard](docs/DASHBOARD.md) for startup and remaining installation checks.

Android uses a Termux endpoint and a separately paired ADB route. The routes report distinct authority and availability; installation does not make an ordinary Android phone root-capable.

The public source preview and existing signed update feed have separate publication steps. Publishing this source does not install an update or create a public update feed. The source snapshot is not yet automatically synchronized with the existing development repository.

## Components

Already enrolled computer, new harness: [set up management](SETUP.md) discovers
the local agent's controller, installs the desktop console and registers MCP.
This requires a compatible controller/package and an explicit management grant;
see the [bootstrap release and authorization prerequisites](docs/MANAGEMENT_BOOTSTRAP.md).

| Component | Placement | Responsibility |
| --- | --- | --- |
| Broker | Native service on the Windows controller | Device registry, grants, durable job records, routing and retained results |
| Endpoint | Each enrolled device | Native execution, files, process supervision, journal and reconnection |
| MCP adapter | Controller or separately authorized operator computer | Stdio by default; optional authenticated loopback Streamable HTTP, structured results and bounded views |
| CLI | Controller or separately authorized operator computer | Administration, manual operation and recovery through the same API; management grants remain local-controller operations |
| ADB adapter | Controller under the paired account | Android shell execution through an explicitly verified device route |
| Tray / notification | Signed-in desktop or Termux | Visible status, options and protected local dashboard launch |
| [Management desktop preview](docs/DESKTOP_MANAGEMENT.md) | Signed-in Windows operator | Shared web management UI in a native application window, with protected local sign-in and remembered dark/light appearance |

The module pins dependencies in `go.mod` and `go.sum`. Verified builds used Go 1.27.3; Android builds used NDK r30/API 24 with cgo for native DNS. Platform service identities and startup behaviour remain distinct. Build and installation procedures are in [Operations](docs/OPERATIONS.md).

## Access and availability

Endpoints initiate connections to a dedicated private broker listener. The authenticated client API is loopback-only. MCP uses stdio by default; its optional HTTP transport is restricted to literal IPv4 loopback and a separate bearer credential. No public reverse proxy, tunnel or WAN port forward is part of this implementation.

Administrative execution is supported when deliberately granted. Enrollment binds device, route, capability and execution profile. The endpoint reports the actual OS identity used for work. A permission failure does not silently switch to another route or account.

Job state survives the client conversation. An observed broker restart and MCP close/reopen recovered the original job without a second invocation. New reasoning occurs when the existing agent runs: Tendril supplies no additional model, planner or unattended reasoning scheduler. The controller must be awake and reachable for new work.

The current tools cover discovery, native execution, small-file read/write/list/stat, retained results, cancellation, resumable transfers and live terminals. Inline file/output limits are 256 KiB; requests, storage and concurrency are bounded. Signed updates, certificate renewal and a Windows user-route installation path are implemented with acceptance limits recorded in the handover. [Tray and notification presence](docs/PRESENCE.md) adds a local entry point on the controller and endpoints. Full Android force-stop/reboot recovery is not verified. Read the [identity migration and recovery corrections](docs/HARDENING.md) before upgrading an existing broker.

## Project map

- [Architecture](docs/ARCHITECTURE.md): component, network and trust boundaries.
- [Protocol](docs/PROTOCOL.md): requests, jobs, execution, files and recovery.
- [Platforms](docs/PLATFORMS.md): native platform contracts and limitations.
- [Decisions](docs/DECISIONS.md): accepted choices and remaining decisions.
- [Roadmap](docs/ROADMAP.md): staged outcomes and release gates.
- [Backlog](docs/BACKLOG.md): issue index and dependencies.
- [Verification](docs/VERIFICATION.md): observed workflows and acceptance criteria.
- [Handover](docs/HANDOVER.md): current development state and next work.
- [Agent coordination](docs/AGENT_COORDINATION.md): contributor coordination, integration boundaries and review practices.
- [Development log](docs/DEVELOPMENT_LOG.md): meaningful changes and evidence.
- [Contributing](CONTRIBUTING.md): development and privacy requirements.

## Repository and licence

GitHub issues own work status, milestones own staged outcomes, and repository documents own the operating contracts. Builds and simulated checks support verification but do not establish a working remote workflow.

No open-source licence is currently supplied. Making source visible does not itself grant a general licence to copy, modify or redistribute it. Deployment inventories, credentials and operational records belong outside source control; examples use generic roles and parameterized paths.
