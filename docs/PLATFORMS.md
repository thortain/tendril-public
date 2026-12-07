# Platform contract

Status: native MVP builds and real workflows are verified on Windows amd64, Ubuntu 24.04 amd64, Android ARM64 and an Android amd64 emulator. [MVP](MVP.md) defines the implemented subset and [Verification](VERIFICATION.md) records evidence. Broader packaging, interactive sessions and complete Android lifecycle behaviour below remain planned rather than universally supported.

Tendril extends an existing agent into enrolled devices. The agent performs the LLM interaction on the controller; endpoints execute tools and return observations. All endpoint connections are private and outbound to the broker. Android ADB is a separate, explicitly paired route.

## Platform targets and evidence

| Target | Delivery | Execution context | Version status |
| --- | --- | --- | --- |
| Windows controller broker | Native executable and Windows service | Dedicated configured service identity; local state directory | Windows amd64 and Go 1.27.3 observed; a broader Windows release matrix is not established |
| Windows endpoint | Native executable and Windows service | Configured service account; an explicitly granted administrative profile may use LocalSystem | Windows amd64 execution as SYSTEM observed; other account/version combinations require verification |
| Ubuntu endpoint | Native executable and systemd service | Configured unprivileged account or explicitly granted root profile | Ubuntu 24.04 amd64 execution as root observed |
| Android Termux | Genuine Android executable and Termux launcher | Termux application UID | Android 17/API 37 ARM64 phone and Android 16/API 36 amd64 emulator observed; NDK r30/API 24 builds with cgo |
| Android ADB | Controller adapter using Android SDK Platform Tools | ADB shell identity on the paired phone | Separate phone route observed; availability remains independent of Termux |

For each additional supported tuple, verify native execution and file access under the intended identity, then record compiler, dependencies and build settings. A generic Linux ARM64 binary is not an Android/Termux build. Confirm ABI, native DNS, executable permissions, shell lookup, certificate handling and private persistence on the real device. The implemented broker uses SQLite; endpoints use JSON journals and do not inherit a SQLite dependency.

Native Windows is a requirement on the controller. WSL, Hyper-V and new Linux VMs are not prerequisites. Release claims name the exact platform tuples actually exercised; other versions remain unsupported or unverified until assessed.

## Shared endpoint behaviour

- Report immutable device ID, selected route, actual OS identity, architecture, agent version, available interpreters and supported capabilities. A display name is not sufficient to identify a target.
- Run with an explicit working directory and profile. Preserve the script bytes, argument boundaries, output bytes, encoding information, exit status and native error details. A common transport does not imply common shell syntax.
- Store keys, job journal and bounded output spool in a private local state directory with permissions appropriate to the execution identity. Do not use the shared storage or a user-mapped drive for broker storage.
- Advertise each capability only when its implementation and current permissions support it. Report unavailable routes and permission failures directly. Do not switch account, shell, route or privilege level as an implicit recovery mechanism.
- Bind authorization to device, capability and execution profile. Arbitrary shell access has the authority of its execution account; it cannot truthfully be advertised as read-only.
- Distinguish loss of transport, loss of endpoint process, loss of execution worker and host restart. Process survival follows the implemented supervision contract, not the lifetime of a network stream.

## Windows

The service supplies execution, file access and managed jobs without a signed-in user. Administrative execution is intentional when granted. An unprivileged profile must reject requests for a stronger identity; changing a request field must never produce elevation.

Service identity, user profile loading, environment, working directory and network-share permissions are explicit configuration. Use authorized UNC paths for shares; do not assume a service sees an interactive user's mapped drives, even when it runs under the same account. [Microsoft service-drive guidance](https://learn.microsoft.com/en-us/windows/win32/services/services-and-redirected-drives).

PowerShell, CMD and direct native-program execution are distinct adapters. Discover installed PowerShell versions and require callers to select an available interpreter. Script payloads travel as content rather than through nested command-line interpolation. Interactive terminals require a separate capability and a native Windows terminal implementation.

A separate enrolled companion in the selected signed-in session can supply user-context work; its at-logon installer is implemented and its full logon drill remains unverified. The [tray companion](PRESENCE.md) provides status and local dashboard launch independently, without enrolling another execution route. Its enrollment, session binding and IPC authorization must be explicit. An unattended service does not imply desktop/UI access, inherited browser state or access to another user's session. If the session is absent or locked in a way that prevents an operation, return that condition.

Use managed process groups suitable for Windows and prove their cancellation behaviour with real children. Job Objects are the intended primitive; breakaway behaviour and processes started through another service must be accounted for rather than described as universally contained. [Microsoft Job Objects](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects).

## Ubuntu

Install a native systemd service with an explicit service identity and local state directory. An unprivileged account is a valid deployment; a root profile is available where granted. No implicit interactive sudo prompt or automatic privilege escalation is part of execution.

Discover shell and executable paths. Define environment inheritance, supplementary groups, umask, locale and file ownership deliberately. User/home paths and mount availability must be probed in the service context, not inferred from an SSH session.

The implementation must select and document a process-supervision strategy, including cancellation of descendants, shutdown and restart behaviour. Validate service-manager containment and worker lifetimes before claiming that jobs survive endpoint restarts. Network disconnection alone must not cause execution to be replayed.

## Android: one device, two routes

The optional [native availability companion](ANDROID_PERSISTENCE.md) supervises
the enrolled Termux runtime through a fixed permission-gated helper. It adds
visible recovery/pause controls and opt-in startup after unlock. It preserves
the Termux UID and does not grant ADB authority. The ADB adapter separately
supports paired wireless discovery with hardware and transport selection checks.
Emulator recovery is observed; full handset lifecycle behaviour is not claimed.

The confirmed first-version choice is Termux shell/files plus paired ADB from the controller. Rooting, device-owner provisioning and a device-policy controller are not required.

| Route | Authority and useful work | Boundaries |
| --- | --- | --- |
| `termux` | Shell tools, Termux-private files, granted shared-storage paths, transfers and jobs as the Termux UID | No assumed access to other apps' private data, ADB permissions or root |
| `adb` | Supported shell operations, package inspection/install, logs, screenshots, app launch and supported input as the paired ADB identity | Pairing, debugging state, phone permissions and connection availability apply; ADB is not root |

Bind the two routes to one logical device through an explicit pairing record and verified device identity. An IP address, mDNS service suffix or friendly name is not a stable identity. Reject ambiguous matches and identity changes; do not attach an arbitrary discovered phone to an existing Termux enrollment. Record route-specific last-seen state, capabilities and actual identity in every operation result.

The identity-binding spike must determine a reliable check across the Termux sandbox and ADB route without assuming Termux can read a hardware serial. An explicit installation nonce challenged through both authorized routes is a candidate; it requires review and real-device validation before it becomes the contract. Keep actual identifiers and pairing material out of Git.

### Termux packaging and availability

Install the executable and private state inside the Termux app's private filesystem. Discover its actual prefix and home; do not hardcode Android package paths. Shared storage is a data destination only when granted and accessible. Verify executable behaviour and file semantics separately from shared-storage visibility.

Choose compatible Termux and Termux:Boot sources; the add-on must share the application's signing identity. Termux:Boot needs one initial manual launch and boot scripts under its documented boot directory. An optional wake-lock setting has a battery cost and is not a promise of uninterrupted reachability. [Termux:Boot instructions](https://github.com/termux/termux-boot/blob/master/README.md).

Android power management can suspend networking and background work. Publish measured behaviour for screen off, unplugged idle/Doze, network changes, reboot and force-stop on the actual supported handset. Display unreachable state honestly and explain which recovery requires a phone-side action. Do not claim that an installed endpoint is always online. [Android Doze and App Standby](https://developer.android.com/training/monitoring-device-state/doze-standby).

### ADB on the controller

Use the configured, explicitly trusted bridge identity. A broker service must not assume it inherits the interactive Windows user's ADB keys, server or paired-device access. Resolve ownership of the ADB adapter and its protected keys during the spike, and verify access under the actual deployed identity.

Keep the ADB server local to the controller. Prefer explicitly authorized USB or Android's paired wireless debugging; never enable legacy TCP/5555 debugging as an automatic fallback. Wireless ADB exposes a separate phone-side connection surface, so the outbound-only claim applies to the Tendril endpoint connection, not to all ADB traffic. [Android ADB documentation](https://developer.android.com/tools/adb).

Pairing and any required phone-side authorization remain visible setup steps. After revocation, network change or debugging being disabled, return a route-specific actionable condition and preserve the separate Termux route. Permission denial does not authorize retrying via ADB.

## Installation and release boundaries

The current source supplies native executables and scripted service/startup
installation. The [delivery contract](PRODUCT_DELIVERY.md) requires a Windows
`.exe` setup wizard (which may wrap an MSI), a simple supported Linux package,
and a signed Android APK with guided setup. Each needs unattended deployment
through the same installation engine. These packages are not established by
the existing helpers. Termux is the current Android compatibility tier; the
separate Android project owns native-runtime and full-installer qualification.

An updater must authenticate the release manifest and payload before installation, enforce the selected version policy, and use an independent recovery mechanism. A failed candidate must be recoverable even when its process never starts or reconnects. Device identity and durable job records survive authorized updates. Backup/restore, key recovery and revocation need a documented operator path before broad rollout.

All listeners remain localhost, LAN or private VPN. Installation must verify the effective bind addresses, firewall scope and absence of a newly public proxy/tunnel/NAT route. Existing unrelated public services are outside Tendril's installation scope.

## Operator references

Before host work, consult the deployment operator's current instructions and identify the authorized target, account and recovery path. Keep host inventories, private domains, credential-provider details and operator notes outside the product repository. The repository's portable contracts do not authorize changes to an unrelated production deployment.
