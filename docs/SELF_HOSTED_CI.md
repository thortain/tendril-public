# Optional dedicated Linux CI

The default source workflow, `.github/workflows/native.yml`, runs native Windows,
native Ubuntu and Ubuntu lab checks for pushes (including `main`), pull requests
and manual dispatch. It requires no external controller, private control
repository, particular machine, hypervisor or self-hosted runner. Hosted runner
availability is separate from a passing test result.

Optional worker tooling under `scripts/ci/` can run additional checks. It is
neither an endpoint dependency nor a replacement for automatic source checks.
Do not skip the default Linux/lab jobs merely because an external status is
expected. See #194.

## Run the portable Linux suite

From a clean checkout on an explicitly selected unprivileged build host:

```sh
bash scripts/ci/run-linux.sh all
```

The entrypoint accepts `native`, `lab` or `all` and checks its pinned Go version
and required tools. `native` and `all` build trimmed-path release binaries with
source/checksum manifests; `lab` alone builds its disposable test binaries.
The lab suite requires PowerShell and a usable private IPv4 address. Supply
`TENDRIL_CI_SOURCE_ROOT` and `TENDRIL_DRILL_IP` when required by the selected
fixture environment. The wrapper derives `TENDRIL_DRILL_CIDR` as that IP's `/32`;
it does not accept a broader caller-selected CIDR. These invocation inputs are
not a stored operator inventory. Keep fixtures away from installed services.

When `RUNNER_TEMP` is set, it must already exist and be writable; the entrypoint
uses it for both `TMPDIR` and `GOTMPDIR`. Otherwise select sufficient scratch
space through the normal environment. The entrypoint does not resize disks or
remove unrelated files. Optional runner-registration hooks establish scratch
before tool-setup actions and check free bytes/inodes. Their limits are defined
in the scripts; they do not imply any particular deployed resource allocation.

## Optional controller and runner

An operator may choose a separate restricted control repository and dedicated
worker. That setup must provide its own workflow, approved source ref, exact
source-bundle/digest verification, result retention and credentials. No such
repository or service is supplied or required by the default source workflow.
Any additional commit status supplements the source checks.

`scripts/ci/controller.py` requires an external configuration file. Its supplied
adapter uses an authorized SSH connection to a Hyper-V management host for VM
address discovery; this is a limitation of that optional adapter, not a product
or build prerequisite. Configuration references must be selected and verified
by the operator. For example, replace all placeholder values before use:

```json
{
  "source_repository": "example-owner/source-project",
  "control_repository": "example-owner/trusted-ci",
  "source_branch": "main",
  "state_directory": "/protected/controller-state",
  "vm_host_ssh": "hypervisor-management-alias",
  "vm_name": "dedicated-worker-vm",
  "worker_host_key_alias": "verified-worker-key-alias",
  "worker_user": "ci-stage",
  "worker_identity_file": "/protected/controller-ssh-key",
  "poll_seconds": 60
}
```

The configuration contains protected path references, never secret values. Keep
actual host names, accounts, repositories, network inventory, service definitions,
provider settings, credentials and operational run history outside this project.
Do not disable host-key checks or change listener/firewall exposure to compensate
for an unconfigured environment.

The controller stages source without executing it locally. It holds an exclusive
lock and persists request identity before dispatch, then recovers an uncertain
response by that identity. It must not duplicate a dispatch or clear active state
without reconciling the recorded run. See `controller.py` for its supported
one-shot and diagnostic modes; a diagnostic failure is not a passing build.

## Provisioning boundaries

The preparation and registration scripts are optional administrative tools,
never build steps. Inspect their complete operations and exact target before
use. The preparation script formats a verified blank work disk, installs OS
packages and creates a dedicated account. Registration installs runner/hooks,
service limits, staging and network restrictions. They must not be run against
an unrelated machine or existing data disk as part of project checkout/build.

Use a dedicated trusted-code boundary. Do not place a persistent private runner
where an arbitrary source PR can select it with a `runs-on` label. Keep controller
credentials outside the worker; runner registration and approved public staging
keys are distinct from source-management credentials. A persistent worker with
cleanup is not a sandbox for malicious code.

Drain recorded jobs before changing a configured worker. Cleanup must remain
limited to owned processes, scratch, recognized archives and bounded caches.
Keep source and result digests with retained test evidence. Operator-specific
storage, billing, backup, kernel and maintenance history belongs outside the
product documentation and does not qualify a release.

## Validation

The source workflow must select both native platforms and the lab suite for all
its declared events without an external service or secret. Preserve existing
check names, pinned tools, race checks, deadlines and fixture isolation. Validate
changes to the workflow with YAML/event-selection checks and the drill inventory.
A hosted scheduling failure establishes no test result.

For an optional worker, verify the exact source digest, suite exit result and
persisted status independently. Keep operational evidence external. Independent
Windows/Linux checks and physical Android acceptance remain distinct; a worker
status cannot substitute for an unexecuted platform workflow.
