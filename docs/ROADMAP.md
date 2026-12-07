# Tendril roadmap

The first release extends the controller's existing agent into Windows, Ubuntu and Android. Each stage has an observable exit condition. Stages describe outcomes, not elapsed time or percentage complete.

Current state: the all-platform MVP is working and installed. Native builds, the first agent tool loop, small files, real broker-restart recovery and a separately bound Android ADB route have evidence in [Verification](VERIFICATION.md). [MVP](MVP.md) defines the shipped subset. Stages below retain the broader release criteria; an MVP does not complete every S3–S6 capability.

| Stage | Outcome | Dependencies | Exit condition |
| --- | --- | --- | --- |
| S1 Native contracts and build spike | Freeze initial device/job/file contracts; select compatible native builds and dependencies | Project foundation | A bounded probe executes on Windows, Ubuntu and Termux; versions, identities and actual file access are recorded. |
| S2 First real agent loop | Private broker, enrollment/grants, baseline endpoints, CLI and MCP, basic durable records and files | S1 | The existing controller-side agent creates a fixture, executes a native script and reads the persisted result on every target platform. |
| S3 Dependable jobs | Reconnect/output replay, crash reconciliation, deadlines, cancellation, quotas and offline queue rules | S2 | Network/broker interruptions recover the same job; uncertain execution remains unknown; cancelled process-tree state is observed. |
| S4 Working sessions and Android depth | Terminals, safe patches/transfers, Windows user context and paired ADB route | S2 plus S3 execution semantics | A real Windows/Ubuntu/Android task completes with route/identity evidence; file conflict and interrupted transfer behaviour is correct. |
| S5 Install and recover | MSI/systemd/Termux startup, signed update manifests, independent recovery, broker backup and identity lifecycle | S3 and S4 | Installed startup is observed, a failed update returns to a working build, and broker restore does not duplicate completed jobs. |
| S6 Lab pilot and first release | Selected devices, operating runbooks and cross-device verification | S5 | One agent conversation completes the multi-device workflow and the release evidence records remaining limitations. |

## First implementation slice

Start with S1's native build spike, especially the Termux packaging/runtime assumptions. Then implement one minimal contract through all layers: list devices, execute a bounded script, write/read a small file and retrieve the job result from the actual MCP tool.

Include all three platforms early. Do not finish an elaborate broker and postpone discovering Android constraints until the end. Windows and Ubuntu platform work can proceed in parallel after the shared contract is fixed; Android work should run alongside them.

## Release demonstration

From one Codex conversation on the controller, create and execute a small script on Windows, send its output to Ubuntu for processing, write the result to a granted Android folder and open it through the paired ADB route. Read back hashes and contents and inspect the visible phone outcome. Interrupt the relevant connection and recover the original work without duplicate execution.

## Tracking rules

GitHub milestones use the S1-S6 names above. Issues carry dependencies and acceptance criteria; [the backlog](BACKLOG.md) is the entry-point index. Close a milestone only when its exit condition has real evidence. A partially working stage retains its outstanding issues and an explicit handover.

Deferred beyond these commitments: public hosting, multi-tenancy, a general RMM dashboard, new LLM orchestration, root/DPC Android editions, a standalone native Android app and speculative transport fallbacks.

A narrower localhost dashboard is in development under #18. Its complete live browser acceptance remains pending; it does not expand the network boundary or imply delivery of a general RMM product.
