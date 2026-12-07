#!/usr/bin/env bash
set -euo pipefail
[[ $(id -u) == 0 ]] || { printf 'Run as root.\n' >&2; exit 1; }
usage() { printf 'Usage: update-linux-endpoint.sh NEW_BINARY [INSTALL_DIR] [--envelope FILE --pubkey FILE [--tendril-cli PATH]] [--verify [DEVICE_ID]]\n' >&2; exit 2; }
envelope=''
pubkey=''
tendril_cli=tendril
verify=0
verify_device=''
unit=tendril-endpoint.service
pos=()
while [[ $# -gt 0 ]]; do
  case $1 in
    --envelope) envelope=${2:?missing path}; shift 2 ;;
    --pubkey) pubkey=${2:?missing path}; shift 2 ;;
    --tendril-cli) tendril_cli=${2:?missing path}; shift 2 ;;
    --verify) verify=1; if [[ ${2:-} =~ ^[0-9a-f]{8,32}$ ]]; then verify_device=$2; shift 2; else shift; fi ;;
    *) pos+=("$1"); shift ;;
  esac
done
[[ ${#pos[@]} -ge 1 && ${#pos[@]} -le 2 ]] || usage
source_binary=$(realpath -- "${pos[0]}")
install_dir=${pos[1]:-/opt/tendril}
[[ -f $source_binary ]] || usage
[[ $install_dir =~ ^/[A-Za-z0-9_./-]+$ && $install_dir != / && $(realpath -m -- "$install_dir") == "$install_dir" ]] || { printf 'Use a canonical absolute installation path without symlinks.\n' >&2; exit 2; }
binary="$install_dir/tendril-endpoint"
[[ $source_binary != "$binary" && ! -L $binary && ! -L "$install_dir/history" ]] || { printf 'Use a separate source binary and ordinary runtime paths.\n' >&2; exit 2; }
if [[ -n $envelope || -n $pubkey ]]; then
  [[ -n $envelope && -n $pubkey ]] || { printf 'The signed gate needs both --envelope and --pubkey.\n' >&2; exit 2; }
  [[ -f $envelope && -f $pubkey ]] || { printf 'Signed gate files missing.\n' >&2; exit 1; }
  "$tendril_cli" update verify-binary -envelope "$envelope" -pubkey "$pubkey" -out "$source_binary" || { printf 'UPDATE_GATE_REJECTED: the signed manifest does not admit this candidate; the service was not touched.\n' >&2; exit 1; }
fi
systemctl is-active --quiet "$unit" || { printf 'Endpoint is not active.\n' >&2; exit 1; }
exec_start=$(systemctl show "$unit" --property=ExecStart --value)
[[ $exec_start == *"path=$binary ;"* ]] || { printf 'Service executable does not match INSTALL_DIR.\n' >&2; exit 1; }
reregistered() {
  local since=$1 deadline=$((SECONDS + 30)) line
  while (( SECONDS < deadline )); do
    line=$(journalctl -u "$unit" --since "$since" -o cat -n 50 -q 2>/dev/null | grep 'registered with broker' || true)
    if [[ -n $line && ( -z $verify_device || $line == *"device=$verify_device"* ) ]]; then return 0; fi
    sleep 2
  done
  return 1
}
rollback() {
  local since=$1
  systemctl stop "$unit" 2>/dev/null || true
  install -m 0755 -o root -g root "$backup" "$binary"
  local restart_ts; restart_ts=$(date -u +%Y-%m-%dT%H:%M:%S)
  systemctl start "$unit"
  if [[ $verify == 1 ]] && ! reregistered "$restart_ts"; then
    printf 'UPDATE_ROLLED_BACK_AND_UNVERIFIED: previous binary started but did not re-register with the broker; needs attention.\n' >&2
  else
    printf 'Update failed; previous binary restored%s.\n' "$([[ $verify == 1 ]] && printf ' and confirmed re-registered with the broker')"
  fi
}
install -d -m 0755 -o root -g root "$install_dir/history"
backup="$install_dir/history/tendril-endpoint-$(date -u +%Y%m%dT%H%M%S%NZ)"
cp --preserve=mode,ownership,timestamps -- "$binary" "$backup"
expected=$(sha256sum "$source_binary" | cut -d' ' -f1)
systemctl stop "$unit"
start_ts=$(date -u +%Y-%m-%dT%H:%M:%S)
if ! install -m 0755 -o root -g root "$source_binary" "$binary" || [[ $(sha256sum "$binary" | cut -d' ' -f1) != "$expected" ]] || ! systemctl start "$unit"; then
  rollback "$start_ts"
  exit 1
fi
if [[ $verify == 1 ]] && ! reregistered "$start_ts"; then
  rollback "$start_ts"
  printf 'UPDATE_ROLLED_BACK: the new binary ran but never registered with the broker within 30s; previous binary restored.\n' >&2
  exit 1
fi
systemctl show "$unit" --property=ActiveState,SubState,User,MainPID,ExecMainStatus
sha256sum "$binary"
printf 'backup=%s\n' "$backup"
