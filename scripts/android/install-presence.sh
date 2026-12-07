#!/usr/bin/env bash
# Run in the already enrolled Termux app. The matching Termux:API APK and
# termux-api package must be installed, with notification permission granted.
set -euo pipefail
source_binary=${1:?built Android tendril-tray binary required}
boot=${2:-}
case "$boot" in ''|boot) ;; *) echo 'Optional second argument must be boot' >&2; exit 2;; esac
command -v termux-notification >/dev/null || { echo 'Install the matching Termux:API add-on and termux-api package first' >&2; exit 1; }
command -v jq >/dev/null || { echo 'Install jq to update the existing endpoint configuration safely' >&2; exit 1; }
runtime="$HOME/.local/share/tendril"
test -f "$runtime/config.json"
if [ "$boot" = boot ] && [ ! -f "$HOME/.termux/boot/10-tendril" ]; then echo 'Initialize the matching Termux:Boot add-on and existing endpoint startup first' >&2; exit 1; fi
umask 077
mkdir -p "$runtime/dashboard" "$runtime/presence" "$HOME/.local/bin"
chmod 700 "$runtime/dashboard" "$runtime/presence"
install -m 700 "$source_binary" "$HOME/.local/bin/tendril-tray"
printf '#!%s/bin/bash\n' "$PREFIX" > "$HOME/.local/bin/start-tendril-tray"
cat >> "$HOME/.local/bin/start-tendril-tray" <<'LAUNCH'
set -eu
umask 077
runtime="$HOME/.local/share/tendril"
exec "$HOME/.local/bin/tendril-tray" -status-file "$runtime/presence/endpoint.json" -state-dir "$runtime/dashboard" >> "$runtime/tray.log" 2>&1
LAUNCH
chmod 700 "$HOME/.local/bin/start-tendril-tray"
next=$(mktemp "$runtime/config-presence.XXXXXX")
trap 'rm -f -- "$next"' EXIT
jq --arg file "$runtime/presence/endpoint.json" '.presence_file = $file' "$runtime/config.json" > "$next"
chmod 600 "$next"
if [ "$(jq -r '.presence_file // ""' "$runtime/config.json")" != "$runtime/presence/endpoint.json" ]; then
    cp -p "$runtime/config.json" "$runtime/config.before-presence.$(date -u +%Y%m%dT%H%M%SZ).json"
    mv "$next" "$runtime/config.json"
fi
if [ "$boot" = boot ]; then
    boot_file="$HOME/.termux/boot/11-tendril-tray"
    printf '#!%s/bin/bash\n# Tendril notification companion\n"$HOME/.local/bin/start-tendril-tray" &\n' "$PREFIX" > "$next"
    if [ -e "$boot_file" ] && ! cmp -s "$next" "$boot_file"; then echo 'Existing companion Boot entry differs; review it before replacement' >&2; exit 1; fi
    install -m 700 "$next" "$boot_file"
fi
echo 'Presence is configured. After active work finishes, restart the matching endpoint build so it reads presence_file.'
echo 'Run start-tendril-tray alongside start-tendril. Boot startup is installed only when the optional boot argument was selected.'
