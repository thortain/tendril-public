# Contributing to Tendril

Start with [AGENTS.md](AGENTS.md) and [the handover](docs/HANDOVER.md). Follow the linked issue's scope and acceptance criteria.

## Work cycle

1. Select the next dependency-ready issue from the current milestone. Check GitHub for current status.
2. Read the relevant contract and record any proposed contract change before building against it.
3. Create a focused branch such as `feat/12-job-output-cursors`, `fix/19-cancel-children` or `docs/7-execution-contract`.
4. Implement the smallest coherent change. Protect identity, private access, durable state and existing data.
5. Verify the meaningful behaviour. Record whether evidence came from a unit test, native process, installed service, real device or actual agent workflow.
6. Update affected documentation, the handover and the development log. Reference the issue in commits and pull requests.
7. Close an issue only when its stated acceptance outcome is met. Record concrete limitations; split remaining work into a linked issue rather than hiding it.

## Evidence

Use the template in [Verification](docs/VERIFICATION.md). Do not commit raw terminal logs, device inventories, private keys, tokens, personal file contents or live job output. Store sanitized summaries or deterministic synthetic fixtures instead.

Describe verified targets by role and platform, such as Windows controller, Ubuntu endpoint or Android phone. Remove account names, hostnames, private domains and local operator paths from prose and examples. Keep deployment-specific instructions in protected operator storage. Required repository/module URLs and contributor authorship remain intact.

Changes to a protocol require focused contract and compatibility checks. Platform integrations require native evidence. Installer, updater and access-boundary claims require installed-system evidence.

## Repository rules

- Use LF in tracked text, except files intentionally requiring another encoding or line ending.
- Keep generated binaries, runtime state and secret material outside tracked paths.
- Pin direct dependencies once selected and track their checksums/lockfiles.
- Do not add placeholder tests, nonfunctional production commands or a passing CI badge before an actual build exists.
- Keep GitHub status and repository handover consistent at meaningful development boundaries.
- Do not add a licence or change visibility by assumption.
