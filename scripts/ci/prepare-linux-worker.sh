#!/usr/bin/env bash
# Provision a dedicated Ubuntu worker. All input values are non-secret.
# Registration is deliberately a separate operation.
set -euo pipefail
[[ $(id -u) -eq 0 ]] || { echo 'Run provisioning as root' >&2; exit 1; }
[[ $# -eq 6 ]] || { echo 'usage: prepare-linux-worker.sh DEVICE SERIAL RUNNER_VERSION RUNNER_SHA256 PWSH_URL PWSH_SHA256' >&2; exit 2; }
device=$1 serial=$2 runner_version=$3 runner_sha=$4 pwsh_url=$5 pwsh_sha=$6
[[ $device =~ ^/dev/sd[b-z]$ && $serial =~ ^[0-9a-f]{32}$ && $runner_version =~ ^2\.[0-9]+\.[0-9]+$ ]]
[[ $runner_sha =~ ^[0-9a-f]{64}$ && $pwsh_sha =~ ^[0-9a-f]{64}$ ]]
[[ $pwsh_url == https://github.com/PowerShell/PowerShell/releases/download/*deb_amd64.deb ]]
[[ $(lsblk -dn -o SERIAL "$device" | tr -d ' ') == "$serial" ]]
[[ $(blockdev --getsize64 "$device") -eq 42949672960 ]]
root=/var/lib/tendril-ci
mkdir -p "$root"
if ! mountpoint -q "$root"; then
  filesystem=$(blkid -o value -s TYPE "$device" || true)
  if [[ -z $filesystem ]]; then
    [[ -z $(blkid -o value -s PTTYPE "$device" || true) ]]
    [[ $(lsblk -nr -o NAME "$device" | wc -l) -eq 1 ]]
    [[ -z $(lsblk -n -o MOUNTPOINT "$device" | tr -d '[:space:]') ]]
    mkfs.ext4 -q -L TENDRIL_CI "$device"
  else
    [[ $filesystem == ext4 && $(blkid -o value -s LABEL "$device") == TENDRIL_CI ]]
  fi
  uuid=$(blkid -o value -s UUID "$device")
  [[ -n $uuid ]]
  if ! grep -q ' # tendril-ci-work$' /etc/fstab; then
    cp -n /etc/fstab /etc/fstab.before-tendril-ci
    printf 'UUID=%s %s ext4 defaults,nosuid,nodev,nofail,x-systemd.device-timeout=15s 0 2 # tendril-ci-work\n' "$uuid" "$root" >> /etc/fstab
  fi
  mount "$root"
fi
[[ $(findmnt -n -o UUID --target "$root") == "$(blkid -o value -s UUID "$device")" ]]
mkdir -p "$root/cache/apt/partial" "$root/setup"
chmod 755 "$root" "$root/cache" "$root/cache/apt"
export DEBIAN_FRONTEND=noninteractive
apt-get update </dev/null
apt-get -y -o "Dir::Cache::archives=$root/cache/apt" upgrade </dev/null
kernel_packages=(linux-generic linux-cloud-tools-generic)
if dpkg-query -W -f='${Status}' linux-azure 2>/dev/null | grep -q 'install ok installed'; then
  kernel_packages=(linux-azure linux-cloud-tools-azure linux-tools-azure)
fi
apt-get install -y --no-install-recommends -o "Dir::Cache::archives=$root/cache/apt" "${kernel_packages[@]}" ca-certificates curl git python3 lsof iproute2 iptables ufw procps psmisc coreutils build-essential time jq unzip </dev/null

if ! id ci-runner >/dev/null 2>&1; then
  useradd --system --user-group --create-home --home-dir "$root/home" --shell /usr/sbin/nologin ci-runner
fi
[[ $(id -u ci-runner) -ne 0 ]]
[[ $(id -nG ci-runner) == ci-runner ]]
mkdir -p "$root/runner" "$root/cache/go-build" "$root/cache/go-mod" "$root/incoming"
chown -R ci-runner:ci-runner "$root/runner" "$root/home" "$root/cache/go-build" "$root/cache/go-mod"
chown "${SUDO_USER:?Provision through the VM administrator}:ci-runner" "$root/incoming"
chmod 750 "$root/runner" "$root/home" "$root/incoming"

fetch_verified() {
  local url=$1 destination=$2 digest=$3
  if ! printf '%s  %s\n' "$digest" "$destination" | sha256sum -c --status - 2>/dev/null; then
    curl --fail --location --proto '=https' --retry 3 --output "$destination" "$url"
    printf '%s  %s\n' "$digest" "$destination" | sha256sum -c -
  fi
}
runner_archive="$root/setup/actions-runner-$runner_version.tar.gz"
fetch_verified "https://github.com/actions/runner/releases/download/v$runner_version/actions-runner-linux-x64-$runner_version.tar.gz" "$runner_archive" "$runner_sha"
[[ ! -f $root/runner/.runner ]] || { echo 'Runner is already configured; refusing to replace it' >&2; exit 1; }
tar -xzf "$runner_archive" -C "$root/runner"
bash "$root/runner/bin/installdependencies.sh" </dev/null
chown -R ci-runner:ci-runner "$root/runner"
pwsh_package="$root/setup/powershell.deb"
fetch_verified "$pwsh_url" "$pwsh_package" "$pwsh_sha"
apt-get install -y -o "Dir::Cache::archives=$root/cache/apt" "$pwsh_package" </dev/null
HOME="$root/home" runuser --preserve-environment -u ci-runner -- "$root/runner/bin/Runner.Listener" --version
pwsh --version

# The GUI is retained for recovery but is not needed at every boot.
systemctl set-default multi-user.target
mkdir -p /etc/systemd/journald.conf.d
printf '[Journal]\nSystemMaxUse=250M\n' > /etc/systemd/journald.conf.d/60-ci-budget.conf
printf 'provisioned\n' > "$root/setup/phase"
findmnt --target "$root" -o TARGET,SOURCE,FSTYPE,SIZE,AVAIL
echo 'Worker dependencies and dedicated work volume are ready.'
