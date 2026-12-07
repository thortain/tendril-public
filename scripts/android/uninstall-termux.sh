#!/usr/bin/env bash
# Run inside the Termux app. Default retains keys, journal and dashboard state.
# --remove-state explicitly ends this installation's enrollment.
set -euo pipefail
remove_state=false
case "${1:-}" in
  '') ;;
  --remove-state) remove_state=true;;
  *) echo 'Usage: uninstall-termux.sh [--remove-state]' >&2; exit 2;;
esac
[ "$#" -le 1 ] || { echo 'Unexpected uninstall arguments' >&2; exit 2; }
case "$HOME" in
  /*) ;;
  *) echo 'An absolute HOME is required' >&2; exit 1;;
esac
case "$HOME/" in
  /|//|*/../*|*/./*) echo 'A non-root HOME without traversal is required' >&2; exit 1;;
esac
umask 077
runtime="$HOME/.local/share/tendril"
endpoint_bin="$HOME/.local/bin/tendril-endpoint"
for tool in pgrep pkill jq sed mkdir flock; do
  command -v "$tool" >/dev/null 2>&1 || { echo "STOP_UNVERIFIED: $tool unavailable; refusing to delete files" >&2; exit 1; }
done
# Stop native companion recovery before stopping any supervised component.
# The app itself is removed through Android Settings; retained state stays paused.
mkdir -p "$runtime/companion"
exec 9>"$runtime/companion/recovery.lock"
flock -w 5 9 || { echo 'STOP_UNVERIFIED: recovery check is busy; retry uninstall after it completes' >&2; exit 1; }
: > "$runtime/companion/paused"
presence="$runtime/presence/endpoint.json"
if [ -f "$runtime/config.json" ]; then
  presence=$(jq -er --arg fallback "$presence" '(.presence_file // $fallback) | select(type == "string" and startswith("/"))' "$runtime/config.json") || exit 1
fi
esc_pat(){ printf '%s' "$1" | sed -e 's/[].[/*^$+?(){}|\\]/\\&/g'; }
# Full-command equality with the supported launchers, never a substring.
LAUNCH_RE="$(esc_pat "$endpoint_bin") -config $(esc_pat "$runtime/config.json")"
TRAY_RE="$(esc_pat "$HOME/.local/bin/tendril-tray") -status-file $(esc_pat "$presence") -state-dir $(esc_pat "$runtime/dashboard")"
UPDATER_RE="$(esc_pat "$HOME/.local/bin/tendril-updater") -config $(esc_pat "$runtime/updater/config.json")"
MANAGER_RE="$(esc_pat "$runtime/installation/tendril-installation") -config $(esc_pat "$runtime/installation/manager.json")"
owned_present(){
  local rc
  if pgrep -f "^${1}\$" >/dev/null; then return 0; else rc=$?; fi
  [ "$rc" = 1 ] && return 1
  echo 'STOP_UNVERIFIED: process inspection failed; refusing to delete files' >&2
  exit 1
}
stop_owned(){
  local rc
  if ! owned_present "$1"; then return 0; fi
  if pkill -TERM -f "^${1}\$"; then :; else
    rc=$?
    [ "$rc" = 1 ] || { echo 'STOP_UNVERIFIED: stop signal failed; refusing to delete files' >&2; exit 1; }
  fi
  for _attempt in 1 2 3 4 5 6 7 8 9 10 11 12; do
    if ! owned_present "$1"; then return 0; fi
    sleep 0.5
  done
  echo 'stop not confirmed within 6s: refusing to delete files under a running component; stop it explicitly and re-run' >&2
  exit 1
}
# Missing/broken inspectors must never be treated as an empty process list.
stop_owned "$MANAGER_RE"
stop_owned "$TRAY_RE"
stop_owned "$UPDATER_RE"
stop_owned "$LAUNCH_RE"
if owned_present "$MANAGER_RE" || owned_present "$TRAY_RE" || owned_present "$UPDATER_RE" || owned_present "$LAUNCH_RE"; then
  echo 'STOP_UNVERIFIED: component restarted; refusing to delete files' >&2
  exit 1
fi
rm -f "$HOME/.termux/boot/10-tendril" "$HOME/.termux/boot/11-tendril-tray" \
  "$HOME/.local/bin/start-tendril" "$HOME/.local/bin/tendril-endpoint" \
  "$HOME/.local/bin/start-tendril-tray" "$HOME/.local/bin/tendril-tray" \
  "$HOME/.local/bin/tendril-updater" "$HOME/.local/bin/tendril-companion"
rm -f "$runtime/installation/start-manager" "$runtime/installation/tendril-installation"
if $remove_state; then
  rm -rf "$runtime"
  echo 'Tendril removed and state deleted; enrollment ended.'
else
  if [ -e "$runtime" ]; then
    printf 'Tendril binaries and boot entries removed; runtime state retained at %s (keys and journal).\n' "$runtime"
    printf 'Remove it manually to end the enrollment, or re-run with --remove-state.\n' >&2
  else
    echo 'Tendril binaries and boot entries removed.'
  fi
fi
