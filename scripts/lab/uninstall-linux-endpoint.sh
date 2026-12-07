#!/usr/bin/env bash
# Explicit local uninstall; root privilege is needed to remove the systemd unit.
# Default keeps the state directory (keys, journal); --remove-state is the
# explicit choice to end this device's enrollment.
set -eu
usage() { printf 'Usage: uninstall-linux-endpoint.sh [--install-dir DIR] [--state-dir DIR] [--remove-state]\n' >&2; }
install_dir=/opt/tendril
state_dir=/var/lib/tendril
remove_state=false
while [[ $# -gt 0 ]]; do
  case $1 in
    --install-dir) install_dir=${2:?missing directory}; shift 2 ;;
    --state-dir) state_dir=${2:?missing directory}; shift 2 ;;
    --remove-state) remove_state=true; shift ;;
    *) usage; exit 2 ;;
  esac
done
[[ $(id -u) == 0 ]] || { printf 'Run as root.\n' >&2; exit 1; }
for path in "$install_dir" "$state_dir"; do
  [[ $path =~ ^/[A-Za-z0-9_./-]+$ && $path != / && $path != /usr && $(realpath -m -- "$path") == "$path" ]] || { printf 'Use canonical absolute paths without symlinks, whitespace or unit specifiers.\n' >&2; exit 2; }
done
managed_supervisor=''
manager_unit=/etc/systemd/system/tendril-installation.service
managed_drop=/etc/systemd/system/tendril-endpoint.service.d/80-console-updates.conf
if [[ -e $manager_unit ]] && grep -Fxq "ExecStart=$install_dir/tendril-installation -config $state_dir/installation/manager.json" "$manager_unit"; then
  systemctl disable --now tendril-installation.service
  rm -f -- "$manager_unit"
  if [[ -f $managed_drop ]] && grep -Fxq "ExecStart=$install_dir/tendril-updater -config $state_dir/installation/supervisor.json" "$managed_drop"; then
    rm -f -- "$managed_drop"
  fi
  systemctl daemon-reload
  rm -f -- "$install_dir/tendril-installation"
  managed_supervisor="$install_dir/tendril-updater"
fi
if [[ -e /etc/systemd/system/tendril-endpoint.service ]]; then
  systemctl disable --now tendril-endpoint.service || true
  rm -f /etc/systemd/system/tendril-endpoint.service
  systemctl daemon-reload
  systemctl reset-failed tendril-endpoint.service || true
  printf 'unit removed\n'
fi
[[ $(systemctl show tendril-endpoint.service --property=LoadState --value) == not-found ]] || { printf 'The unit is still loaded; investigate before removing files.\n' >&2; exit 1; }
if [[ -n $managed_supervisor ]]; then rm -f -- "$managed_supervisor"; fi
if [[ -e $install_dir/tendril-endpoint ]]; then
  rm -f "$install_dir/tendril-endpoint"
  rmdir "$install_dir" 2>/dev/null || true
  printf 'binary removed from %s\n' "$install_dir"
fi
if $remove_state; then
  if [[ -e $state_dir ]]; then rm -rf "$state_dir"; printf 'state removed: %s (enrollment ended)\n' "$state_dir"; fi
else
  if [[ -e $state_dir ]]; then
    printf 'state retained: %s (keys and replay journal; enrollment preserved)\n' "$state_dir"
    ls -ld "$state_dir" >&2
  fi
fi
