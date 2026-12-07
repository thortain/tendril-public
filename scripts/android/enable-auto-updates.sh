#!/usr/bin/env bash
# Run inside the enrolled Termux app after the matching endpoint was bootstrapped.
# Do not invoke on an ADB-shell route or a physical phone without authorization.
set -euo pipefail
updater=${1:?built Android updater binary required}
config=${2:?absolute updater config required}
command -v jq >/dev/null
runtime="$HOME/.local/share/tendril"
launcher="$HOME/.local/bin/start-tendril"
test -f "$runtime/config.json"
test "$(jq -r '.endpoint_config' "$config")" = "$runtime/config.json"
test "$(jq -r '.binary' "$config")" = "$HOME/.local/bin/tendril-endpoint"
# Installation prepares the launch path. It never kills a running Termux process.
# A live launcher must be stopped deliberately after active work drains.
if pgrep -f '(^|/)tendril-(endpoint|updater)( |$)' >/dev/null; then
    echo 'Finish work and stop the existing endpoint before enabling its supervisor' >&2; exit 1
else
    rc=$?
    test "$rc" = 1 || { echo 'Process inspection failed' >&2; exit 1; }
fi
umask 077
install -m 700 "$updater" "$HOME/.local/bin/tendril-updater"
"$HOME/.local/bin/tendril-updater" -config "$config" -check-config
if [ -e "$launcher" ]; then
    grep -F 'exec "$HOME/.local/bin/tendril-endpoint" -config "$runtime/config.json"' "$launcher" >/dev/null || { echo 'Existing launcher differs; reconcile it before replacement' >&2; exit 1; }
    cp -p "$launcher" "$runtime/start-tendril.before-auto"
fi
printf '#!%s/bin/bash\nset -eu\numask 077\ntermux-wake-lock\nexec "$HOME/.local/bin/tendril-updater" -config %q\n' "$PREFIX" "$config" > "$launcher"
chmod 700 "$launcher"
echo 'Automatic updater configured. Run start-tendril; an existing Termux:Boot entry uses the same launcher.'
