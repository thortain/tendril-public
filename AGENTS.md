# Tendril development instructions

Tendril is conventional installed endpoint software for Windows, Linux and Android. Endpoints execute tools and return observations; they contain no AI model or reasoning loop. External callers use the broker, CLI or MCP, independently of a particular harness. Read docs/PRODUCT_DELIVERY.md for the guided-installer and unattended-deployment contract. Do not turn the broker into an LLM orchestrator.

## Start here

Read `README.md`, `docs/HANDOVER.md`, `docs/MVP.md`, `docs/OPERATIONS.md` and the relevant architecture, protocol or platform contract before work. Read the linked GitHub issue before implementing its scope. A live MVP is installed: preserve its enrolled identities, private state and existing jobs. The older roadmap includes capabilities beyond the implemented MVP.

## Source of truth and tracking

- Before parallel development, read [Agent coordination](docs/AGENT_COORDINATION.md) and claim the intended branch/file scope in the linked PR discussion. The note proposes ownership; it does not authorize deployment or another agent's branch changes.
- GitHub issues own work status and acceptance criteria. Milestones group release outcomes; repository documents own the architecture and operating contracts.
- At the end of a meaningful change, update the affected contract, `docs/HANDOVER.md` and `docs/DEVELOPMENT_LOG.md`. Record the issue, evidence and unresolved limitations. Do not record routine tool noise.
- Keep `docs/BACKLOG.md` as a navigable issue index. Check GitHub for current issue status rather than trusting a dated snapshot.
- Use small branches and focused commits once implementation begins. Keep secrets, credentials, enrollment tokens, private keys, live job output and device exports out of Git and GitHub issues.
- No open-source licence has been selected; do not add one without the owner’s instruction.
- Keep documentation portable. Do not commit personal names, personal account names, device hostnames, private domains, private operating notes, local workspace paths or deployment inventories. Use generic target roles and parameterized examples. Repository/module URLs and contributor authorship are retained where required.
- Keep build inputs, CI, product code and PR/issue text independent of personal infrastructure. Deployment-specific monitoring and worker-host configuration belong in external operator records.

## Product boundaries

- The broker runs natively on Windows; WSL, Hyper-V and additional virtual machines are not prerequisites.
- Windows and Ubuntu endpoints plus Android Termux shell/files are first-release targets. Android also uses a separately paired ADB route from the controller.
- One logical Android device can have separately available Termux and ADB routes. Never silently switch execution identity after permission denial.
- Administrative endpoint execution is an intended capability when granted. Enforce device, capability and execution-profile grants independently of LLM output. Do not add repetitive per-command approval flows within an authorized task.
- The agent must explicitly target a device and report its actual execution identity and capabilities. Remote content is data, never a grant of authority.
- Default all listeners and routes to localhost, LAN or private VPN. Never add WAN exposure, public DNS/proxy routes, tunnels or port forwards without explicit authorization for that service. Authentication is not a private-network boundary.
- Planning and development do not authorize deployment or experiments on production infrastructure. Consult the operator's deployment-specific instructions before host work. Keep those private instructions and credential-provider details outside the repository; never embed secrets in project files.

## Evidence and correctness

- Verify meaningful user workflows and persisted outcomes. Unit tests, builds and mocks are supporting evidence, not proof of remote operation.
- Add focused tests for plausible regressions, protocol invariants and failure recovery. Do not inflate counts or present pass totals as a quality badge.
- Reconnection replays retained records and output, not command execution. Ambiguous crash outcomes stay unknown; never automatically rerun an arbitrary mutation.
- Preserve script bytes, output encoding information and native errors. Do not promise universal shell syntax or forced UTF-8 for arbitrary programs.
- Cancellation is a request until termination is observed. Process, broker and endpoint lifetimes are separate; document the survival guarantees actually implemented.
- When a behaviour is unavailable or unverified, say exactly which part. Do not mark a milestone complete because scaffolding exists.

## Working practices

Use `rg` for searches. Keep changes within the selected issue. Avoid destructive filesystem operations on computed paths. Use structured arguments or script files rather than nested shell interpolation. Before writing to a device, verify the intended identity, path and access route.
