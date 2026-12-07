# Installed-agent delivery contract

This is the product requirement. The status table distinguishes implemented
components from unfinished delivery. Packaging is tracked in #12,
harness acceptance in #131, and
standalone CI in #194.

## Product boundary

Tendril endpoints are conventional installed software agents for Windows, Linux
and Android. They authenticate to a configured broker, execute authorized tools
under their actual OS identity, and retain job observations. They contain no
language model, reasoning loop, model-provider credential or dependency on an
AI subscription. A local CLI or dashboard can operate the product without an AI.

The broker owns routing, authorization and durable records. MCP and the CLI are
interfaces for external callers, including Codex, OpenClaw and other harnesses.
Those callers may supply reasoning; changing callers must not require replacing
or re-enrolling the endpoint. A harness-specific settings snippet is an optional
adapter, not a different endpoint build. The current controller product targets
native Windows; generic Linux endpoint support does not claim a qualified Linux
controller distribution or every Linux distribution.

## Delivery status

| Platform/interface | Implemented source | Required delivery still open |
| --- | --- | --- |
| Windows endpoint | Native executable, SCM service mode, scripted install/update/uninstall helpers | Signed `.exe` setup wizard, unattended mode using the same installation engine, repair/upgrade/uninstall qualification and distributable release |
| Linux endpoint | Native executable and parameterized systemd install/uninstall helpers; Ubuntu is the qualified initial target | Simple supported package/install entrypoint, unattended configuration, packaging and lifecycle acceptance on each declared distribution/architecture |
| Android endpoint | Android/Termux executable plus native companion and separate Android project | Signed APK with guided setup and a qualified packaged native runtime; managed unattended delivery and complete installer/enrollment integration |
| Harness connection | CLI, MCP stdio, optional authenticated loopback HTTP, generated integration snippets | Complete installation-to-command acceptance in each claimed receiving harness; SDK checks alone do not qualify Codex/OpenClaw versions |

There is currently no Windows setup-wizard project or published release asset in
this repository. The existing service scripts require staged binaries and
configuration. The Android fork still executes tools through Termux; its journal
and plan helpers do not constitute a complete installer or a native replacement.

## One installation engine, two entry paths

- **Interactive:** a Windows `.exe` wizard, a straightforward Linux package/install
  flow, and Android APK setup collect only necessary configuration, show actual
  prerequisites/permissions, and finish with verified enrollment and service state.
- **Unattended:** the same transaction accepts protected configuration/credential
  references, has documented exit codes and a machine-readable sanitized result,
  performs no hidden prompting, and supports explicit no-reboot operation.
- Both paths use the same validation, identity preservation, update verification,
  repair and uninstall rules. Repeating or resuming installation must reconcile
  its retained transaction and identity; an unknown result is never a new install.
- The broker address, trust material, execution profile and capabilities are
  installation inputs. Releases contain no operator host, account, network,
  monitoring product, private workspace, token or enrollment inventory.

Codex, OpenClaw, an RMM or a script can orchestrate unattended installation through
an authorized OS execution/distribution channel. A fresh machine still needs
that channel and required OS permissions; Tendril cannot bootstrap through an
endpoint that has not yet been installed. Android user-consent and management
permissions remain real prerequisites; managed delivery must use an authorized
platform channel. Setup must not bypass them or silently switch to ADB/root.

## Release acceptance

The management console's **Update** action is the required delivery path for
future installed-agent releases. A release is not ready merely because source
or binaries were published: the configured trusted feed must contain the
matching signed manifest and artifacts, and an eligible online agent must be
able to fetch, verify, install, reconnect and report the exact build through
that action. Ordinary job or receipt pressure must not strand an available
independent update supervisor. Unknown outcomes remain visible and are never
silently replayed. Disconnected devices cannot install until reachable.

For installations with an independent installation manager, publish the signed
multi-platform release to the broker's release directory. The ordinary device
action replaces the installed endpoint and supervisor together. The desktop
companion has a separate local broker update action. Existing endpoint-only
supervisors require a one-time installation-manager bootstrap. Verify the
installation-specific action, durable receipt and connected build before
claiming coverage on a device. See [Automatic updates](AUTOMATIC_UPDATES.md).

On disposable supported targets, observe the actual wizard/install and unattended
paths, then independently read back installation, identity, service state and
enrollment. Exercise a command and file write/readback from an independent CLI
or MCP caller, close that caller, reconnect and recover the original job without
re-execution. Verify repeat install, repair, compatible upgrade, interrupted
setup, refusal paths and explicit uninstall/data retention choices.

Claim a receiving harness only after its real tool turn completes that workflow.
Record version/platform coverage and unverified lifecycle cases; builds, fixture
tests and exported snippets are supporting evidence. Development and CI may use
optional external workers, but the product and its default source checks must
work without any personal infrastructure.
