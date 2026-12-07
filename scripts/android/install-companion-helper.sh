#!/usr/bin/env bash
# Run inside enrolled Termux. Enabling RUN_COMMAND remains an explicit setup step.
set -euo pipefail
umask 077
source=${1:?companion-helper.sh path required}
test -f "$HOME/.local/share/tendril/config.json"
command -v jq >/dev/null
command -v flock >/dev/null
command -v timeout >/dev/null
target="$HOME/.local/bin/tendril-companion"
mkdir -p "$HOME/.local/bin" "$HOME/.local/share/tendril/companion"
if [[ -f "$target" ]]; then cp -p -- "$target" "$HOME/.local/share/tendril/companion/helper.before"; fi
next=$(mktemp "$HOME/.local/bin/.companion.XXXXXXXX")
trap 'rm -f -- "$next"' EXIT
printf '#!%s/bin/bash\n' "$PREFIX" > "$next"
tail -n +2 "$source" | tr -d '\r' >> "$next"
chmod 700 "$next"
bash -n "$next"
mv -- "$next" "$target"
"$target" status
printf 'Helper installed. Enable allow-external-apps in Termux properties and grant only the Tendril companion RUN_COMMAND permission.\n'
