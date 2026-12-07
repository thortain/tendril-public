#!/bin/sh
# Remove the Tendril broker snapshot timer. Snapshot files are operator
# data: they stay on disk and are removed explicitly, never here.
set -eu
[ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
systemctl disable --now tendril-host-backup.timer 2>/dev/null || true
systemctl stop tendril-host-backup.service 2>/dev/null || true
rm -f /etc/systemd/system/tendril-host-backup.timer /etc/systemd/system/tendril-host-backup.service /usr/local/bin/tendril-backup-host.sh
systemctl daemon-reload
echo 'snapshot timer removed; snapshot files retained'
