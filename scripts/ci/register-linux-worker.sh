#!/usr/bin/env bash
# Dedicated worker only. Supply the short-lived runner registration token on stdin.
set -euo pipefail
[[ $(id -u) -eq 0 && $# -eq 3 ]]
repository=$1 runner_name=$2 staging_key=$3
[[ $repository =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]]
[[ $runner_name =~ ^[A-Za-z0-9_.-]+$ ]]
[[ $staging_key == 'ssh-ed25519 '* && $staging_key != *$'\n'* ]]
administrator=${SUDO_USER:?Use the dedicated VM administrator}
[[ $administrator =~ ^[a-z_][a-z0-9_-]*$ ]]
root=/var/lib/tendril-ci
mountpoint -q "$root"
phase=$(cat "$root/setup/phase")
[[ $phase == provisioned || $phase == registered ]]
[[ $(id -nG ci-runner) == ci-runner ]]
if [[ -f $root/runner/.runner ]]; then
  python3 - "$root/runner/.runner" "https://github.com/$repository" <<'PY'
import json,sys
with open(sys.argv[1], encoding='utf-8-sig') as stream:
    assert json.load(stream)['gitHubUrl'].rstrip('/') == sys.argv[2], 'Existing runner belongs to another repository'
PY
fi

# A different UID can write bundles but cannot run commands or forward ports.
id ci-stage >/dev/null 2>&1 || useradd --system --user-group --no-create-home --home-dir /incoming --shell /usr/sbin/nologin ci-stage
chown root:root "$root"
chmod 755 "$root"
chown ci-stage:ci-runner "$root/incoming"
chmod 2750 "$root/incoming"
find "$root/incoming" -maxdepth 1 -type f -name '*.bundle' -exec chgrp -h ci-runner -- {} +
install -d -m 755 /etc/ssh/authorized_keys
printf '%s\n' "$staging_key" > /etc/ssh/authorized_keys/ci-stage
chmod 644 /etc/ssh/authorized_keys/ci-stage
cat > /etc/ssh/sshd_config.d/60-ci-worker.conf <<EOF
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
AllowUsers $administrator ci-stage
Match User ci-stage
    AuthorizedKeysFile /etc/ssh/authorized_keys/ci-stage
    ChrootDirectory $root
    ForceCommand internal-sftp -d /incoming
    DisableForwarding yes
    PermitTTY no
    X11Forwarding no
Match all
EOF
sshd -t
systemctl reload ssh

# Restrict job egress without changing the administrator or staging accounts.
install -d -m 755 /usr/local/libexec/tendril-ci
cat > /usr/local/libexec/tendril-ci/network <<'EOF'
#!/bin/bash
set -euo pipefail
uid=$(id -u ci-runner)
for tool in iptables ip6tables; do
  "$tool" -w -N TENDRIL_CI 2>/dev/null || true
  "$tool" -w -F TENDRIL_CI
  "$tool" -w -A TENDRIL_CI -o lo -j ACCEPT
  if [[ $tool == iptables ]]; then
    for network in 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 100.64.0.0/10; do
      "$tool" -w -A TENDRIL_CI -d "$network" -j REJECT
    done
    "$tool" -w -A TENDRIL_CI -p tcp --dport 443 -j ACCEPT
  fi
  "$tool" -w -A TENDRIL_CI -j REJECT
  "$tool" -w -C OUTPUT -m owner --uid-owner "$uid" -j TENDRIL_CI 2>/dev/null || "$tool" -w -I OUTPUT 1 -m owner --uid-owner "$uid" -j TENDRIL_CI
done
EOF
chmod 755 /usr/local/libexec/tendril-ci/network
cat > /etc/systemd/system/tendril-ci-network.service <<'EOF'
[Unit]
Description=Restrict dedicated CI job egress
Before=network-online.target
[Service]
Type=oneshot
ExecStart=/usr/local/libexec/tendril-ci/network
RemainAfterExit=yes
[Install]
WantedBy=multi-user.target
EOF

cat > /usr/local/libexec/tendril-ci/cleanup.py <<'PY'
#!/usr/bin/python3
"""Remove only this dedicated job UID's children and scratch state."""
import os
from pathlib import Path
import shutil
import signal
import subprocess
import time

uid = os.getuid()
assert uid != 0

def clear_cache(cache):
    # Preserve the cache root: its parent belongs to the administrator.
    subprocess.run(['chmod', '-R', 'u+w', str(cache)], check=True)
    for child in cache.iterdir():
        if child.is_dir() and not child.is_symlink():
            shutil.rmtree(child)
        else:
            child.unlink()

protected = set()
pid = os.getpid()
while pid > 1 and pid not in protected:
    protected.add(pid)
    try:
        pid = int(Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()[1])
    except (FileNotFoundError, ProcessLookupError):
        break

def remaining():
    result = []
    for path in Path('/proc').iterdir():
        if path.name.isdigit() and int(path.name) not in protected:
            try:
                if path.stat().st_uid == uid:
                    result.append(int(path.name))
            except FileNotFoundError:
                pass
    return result

for sig in (signal.SIGTERM, signal.SIGKILL):
    for pid in remaining():
        try:
            os.kill(pid, sig)
        except ProcessLookupError:
            pass
    time.sleep(1)

work = Path('/var/lib/tendril-ci/runner/_work')
if work.is_dir():
    for path in work.iterdir():
        if path.name == '_tool':
            continue
        if path.name == '_temp':
            children = [p for p in path.iterdir() if p.name != '_runner_file_commands']
        else:
            children = [path]
        for child in children:
            if child.is_symlink() or child.is_file():
                child.unlink(missing_ok=True)
            elif child.is_dir():
                shutil.rmtree(child)
for name in ('go-build', 'go-mod'):
    cache = Path('/var/lib/tendril-ci/cache') / name
    size = int(subprocess.check_output(['du', '-sm', str(cache)], text=True).split()[0])
    if size > 4096:
        clear_cache(cache)
        print(f'Cleared oversized dedicated {name} cache.', flush=True)
logs = sorted(Path('/var/lib/tendril-ci/runner/_diag').glob('*.log'), key=lambda path: path.stat().st_mtime)
for path in logs[:-20]:
    path.unlink(missing_ok=True)
print('Dedicated job processes and scratch state cleaned.', flush=True)
PY
cat > /usr/local/libexec/tendril-ci/job-completed.sh <<'EOF'
#!/bin/bash
set -euo pipefail
timeout --kill-after=5s 45s /usr/bin/python3 /usr/local/libexec/tendril-ci/cleanup.py
EOF
cat > /usr/local/libexec/tendril-ci/job-started.sh <<'EOF'
#!/bin/bash
set -euo pipefail
[[ $(id -u) -ne 0 ]]
mountpoint -q /var/lib/tendril-ci
scratch=/var/lib/tendril-ci/runner/_work/_temp
[[ ${TMPDIR:-} == "$scratch" && ${GOTMPDIR:-} == "$scratch" ]] || {
  echo 'Runner service must place TMPDIR and GOTMPDIR on the work volume before actions start.' >&2; exit 1;
}
[[ -d $scratch && ! -L $scratch && -w $scratch ]] || {
  echo 'Runner scratch must be an existing writable directory, not a symlink.' >&2; exit 1;
}
[[ $(stat -c %d "$scratch") == $(stat -c %d /var/lib/tendril-ci) ]] || {
  echo 'Runner scratch must reside on the mounted CI work filesystem.' >&2; exit 1;
}
[[ $(df --output=avail -k /var/lib/tendril-ci | tail -1) -ge 5242880 ]] || {
  echo 'CI work filesystem has less than 5 GiB free; operator maintenance is required.' >&2; exit 1;
}
[[ $(df --output=avail -k / | tail -1) -ge 262144 ]] || {
  echo 'OS filesystem has less than 256 MiB free; operator maintenance is required.' >&2; exit 1;
}
for volume in / /var/lib/tendril-ci; do
  [[ $(df --output=iavail "$volume" | tail -1) -ge 4096 ]] || {
    echo "Insufficient free inodes on $volume; operator maintenance is required." >&2; exit 1;
  }
done
echo 'Dedicated unprivileged worker and disk headroom verified.'
EOF
chmod 755 /usr/local/libexec/tendril-ci/{cleanup.py,job-completed.sh,job-started.sh}

cd "$root/runner"
if [[ ! -f .runner ]]; then
  # A prior administrator-side diagnostic may have created this directory.
  if [[ -d _diag ]]; then chown -R ci-runner:ci-runner _diag; fi
  read -r ACTIONS_RUNNER_INPUT_TOKEN
  [[ ${#ACTIONS_RUNNER_INPUT_TOKEN} -ge 10 ]]
  export ACTIONS_RUNNER_INPUT_TOKEN
  HOME="$root/home" runuser --preserve-environment -u ci-runner -- ./config.sh --url "https://github.com/$repository" --name "$runner_name" --labels trusted-linux-x64 --work _work --unattended
  unset ACTIONS_RUNNER_INPUT_TOKEN
fi
if [[ ! -f .service ]]; then
  ./svc.sh install ci-runner
fi
service=$(cat .service)
[[ $service =~ ^actions\.runner\.[A-Za-z0-9_.-]+\.service$ ]]
# setup-go and other actions run before the source entrypoint can export these.
# Keep their scratch on the same volume and under the same completion-hook cleanup.
install -d -o ci-runner -g ci-runner -m 700 "$root/runner/_work/_temp"
install -d -m 755 "/etc/systemd/system/$service.d"
cat > "/etc/systemd/system/$service.d/60-ci-limits.conf" <<EOF
[Unit]
RequiresMountsFor=$root
Requires=tendril-ci-network.service
After=tendril-ci-network.service network-online.target
Wants=network-online.target
[Service]
CPUQuota=200%
MemoryHigh=2G
MemoryMax=2500M
TasksMax=1024
LimitCORE=0
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
CapabilityBoundingSet=
ReadWritePaths=$root/runner $root/home $root/cache/go-build $root/cache/go-mod
Environment=HOME=$root/home
Environment=GOMAXPROCS=2
Environment=GOFLAGS=-p=1
Environment=GOMEMLIMIT=1536MiB
Environment=GOCACHE=$root/cache/go-build
Environment=GOMODCACHE=$root/cache/go-mod
Environment=TMPDIR=$root/runner/_work/_temp
Environment=GOTMPDIR=$root/runner/_work/_temp
Environment=ACTIONS_RUNNER_HOOK_JOB_STARTED=/usr/local/libexec/tendril-ci/job-started.sh
Environment=ACTIONS_RUNNER_HOOK_JOB_COMPLETED=/usr/local/libexec/tendril-ci/job-completed.sh
KillMode=control-group
Restart=always
RestartSec=5
EOF
systemctl daemon-reload
systemctl enable --now tendril-ci-network.service
systemctl enable "$service"
systemctl restart "$service"
# The worker needs only private SSH management; no public ingress is allowed.
ufw default deny incoming
ufw default allow outgoing
for network in 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16; do
  ufw allow from "$network" to any port 22 proto tcp
done
ufw --force enable
systemctl restart tendril-ci-network.service
for desktop in xrdp xrdp-sesman gdm3; do
  if systemctl cat "$desktop.service" >/dev/null 2>&1; then
    systemctl disable --now "$desktop.service"
  fi
done
printf 'registered\n' > "$root/setup/phase"
systemctl show "$service" -p ActiveState -p User -p CPUQuotaPerSecUSec -p MemoryMax -p NoNewPrivileges
echo 'Runner registered with private control repository and resource restrictions.'
