#!/usr/bin/env bash
# Per-user tray startup for an Ubuntu desktop (XDG autostart). Removing it
# never touches the service, agent or journals.
# Usage: presence-ubuntu-autostart.sh install [-- extra presence-ubuntu.py args]
#        presence-ubuntu-autostart.sh remove
set -euo pipefail
autostart_dir=${XDG_CONFIG_HOME:-$HOME/.config}/autostart
target=$autostart_dir/tendril-tray.desktop
script=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)/presence-ubuntu.py
case ${1:-} in
  install)
    printf 'This Python tray installer is superseded. Use scripts/lab/install-tray.sh and docs/PRESENCE.md. Remove the legacy autostart entry before enabling native startup.\n' >&2
    exit 1
    shift || true
    [ -f "$script" ] || { printf 'presence-ubuntu.py not found next to this script\n' >&2; exit 1; }
    mkdir -p "$autostart_dir"
    {
      printf '%s\n' '[Desktop Entry]' 'Type=Application' 'Name=Tendril tray' \
        'Comment=Per-user Tendril presence tray; not the service' \
        "Exec=/usr/bin/python3 $script $*" 'Terminal=false' 'X-GNOME-Autostart-enabled=true'
    } > "$target"
    printf 'installed %s (starts at next sign-in; run the script directly to start now)\n' "$target"
    ;;
  remove)
    rm -f "$target"
    printf 'autostart entry removed; agent and service execution unaffected\n'
    ;;
  *) printf 'usage: %s install [args] | remove\n' "$0" >&2; exit 2 ;;
esac
