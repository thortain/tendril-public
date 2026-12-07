#!/usr/bin/env bash
# Run as the intended desktop user, never as the endpoint service account.
set -euo pipefail
source_binary=${1:?tray binary required}
status_file=${2:?absolute non-secret endpoint status file required}
case "$status_file" in /*) ;; *) echo 'Absolute status file required' >&2; exit 2;; esac
runtime="$HOME/.local/share/tendril"
binary="$HOME/.local/bin/tendril-tray"
mkdir -p "$runtime/dashboard" "$HOME/.local/bin" "$HOME/.config/autostart" "$HOME/.local/share/applications"
chmod 700 "$runtime" "$runtime/dashboard"
install -m 700 "$source_binary" "$binary"
# Use a fixed wrapper so Desktop Entry parsing never interprets operator paths.
wrapper="$runtime/start-tray"
printf '#!/usr/bin/env bash\nexec %q -status-file %q -state-dir %q\n' "$binary" "$status_file" "$runtime/dashboard" > "$wrapper"
chmod 700 "$wrapper"
entry="$HOME/.config/autostart/tendril.desktop"
"$binary" -status-file "$status_file" -state-dir "$runtime/dashboard" -autostart on
cp "$entry" "$HOME/.local/share/applications/tendril.desktop"
echo 'Installed for this account. Open Tendril from Applications, or sign in to the desktop.'
