#!/usr/bin/env bash
# Explicit local install; root privilege is needed to create the systemd unit.
set -euo pipefail
[[ $(id -u) == 0 ]] || { printf 'Run as root.\n' >&2; exit 1; }
update_inputs=()
if [[ ${1:-} == --console-updates ]]; then
  [[ $# -ge 7 ]] || { echo 'Expected --console-updates UPDATER UPDATER_SHA256 PUBLIC_KEY PIN_FILE_SHA256 before BINARY CONFIG' >&2; exit 2; }
  update_inputs=(--signed-updater "$2" --updater-sha256 "$3" --public-key "$4" --pin-file-sha256 "$5")
  [[ $3 =~ ^[a-f0-9]{64}$ && $5 =~ ^[a-f0-9]{64}$ ]] || { echo 'Invalid release digest' >&2; exit 2; }
  [[ $(sha256sum -- "$2" | cut -d " " -f1) == "$3" && $(sha256sum -- "$4" | cut -d " " -f1) == "$5" ]] || { echo 'Bootstrap input differs from verified publication' >&2; exit 2; }
  shift 5
fi
[[ $# -ge 2 && $# -le 5 ]] || { printf 'Usage: install-linux-endpoint.sh BINARY CONFIG [INSTALL_DIR] [STATE_DIR] [SERVICE_USER]\n' >&2; exit 2; }
source_binary=$(realpath -- "$1")
source_config=$(realpath -- "$2")
install_dir=${3:-/opt/tendril}
state_dir=${4:-/var/lib/tendril}
service_user=${5:-root}
for path in "$install_dir" "$state_dir"; do
  [[ $path =~ ^/[A-Za-z0-9_./-]+$ && $path != / && $(realpath -m -- "$path") == "$path" ]] || { printf 'Use canonical absolute paths without symlinks, whitespace or unit specifiers.\n' >&2; exit 2; }
done
[[ $service_user =~ ^[a-z_][a-z0-9_-]*[$]?$ ]] || { printf 'Invalid service account.\n' >&2; exit 2; }
if (( ${#update_inputs[@]} )) && [[ $service_user != root ]]; then
  echo 'System installation management requires the root-owned service layout' >&2; exit 2
fi
service_group=$(id -gn "$service_user")
[[ -f $source_binary && -f $source_config ]] || { printf 'Binary or config missing.\n' >&2; exit 1; }
[[ ! -e /etc/systemd/system/tendril-endpoint.service ]] || { printf 'Unit already exists; review the scoped update procedure.\n' >&2; exit 1; }
[[ $(systemctl show tendril-endpoint.service --property=LoadState --value) == not-found ]] || { printf 'A unit with this name already exists.\n' >&2; exit 1; }
install -d -m 0755 -o root -g root "$install_dir"
install -d -m 0700 -o "$service_user" -g "$service_group" "$state_dir"
install -m 0755 -o root -g root "$source_binary" "$install_dir/tendril-endpoint"
if [[ $source_config != "$state_dir/endpoint.json" ]]; then
  install -m 0600 -o "$service_user" -g "$service_group" "$source_config" "$state_dir/endpoint.json"
else
  chown "$service_user:$service_group" "$state_dir/endpoint.json"
  chmod 0600 "$state_dir/endpoint.json"
fi
cat > /etc/systemd/system/tendril-endpoint.service <<UNIT
[Unit]
Description=Tendril outbound endpoint
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=$service_user
Group=$service_group
WorkingDirectory=$state_dir
ExecStart=$install_dir/tendril-endpoint -config $state_dir/endpoint.json
Restart=on-failure
RestartSec=5
UMask=0077
TimeoutStopSec=30
KillMode=control-group

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --now tendril-endpoint.service
systemctl show tendril-endpoint.service --property=ActiveState,SubState,User,Group,MainPID,ExecMainStatus
sha256sum "$install_dir/tendril-endpoint"

if (( ${#update_inputs[@]} )); then
  python3 "$(dirname "$0")/enable-linux-console-updates.py" --endpoint "$install_dir/tendril-endpoint" --endpoint-config "$state_dir/endpoint.json" "${update_inputs[@]}"
fi
