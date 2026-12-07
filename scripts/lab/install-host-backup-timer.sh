#!/bin/sh
# Install a systemd timer that snapshots a running Tendril broker on a
# calendar schedule. Root-owned units; the backup runs as root reading the
# root-owned runtime (Ubuntu endpoint/host layout).
#
# Default schedule: daily 02:30 with jitter and catch-up (Persistent).
# --test-interval SECONDS switches the timer to boot-relative firing for a
# rehearsal on a fresh host or container; remove it for production.
set -eu

BIN=''
CONFIG=''
SNAPDIR=''
KEEP=7
ONCALENDAR='*-*-* 02:30:00'
TESTINTERVAL=''

usage() {
	echo 'usage: install-host-backup-timer.sh -bin tendril-host -config host.json -snapshots DIR [-keep N] [-on-calendar EXPR] [--test-interval SECONDS]' >&2
	exit 2
}

while [ $# -gt 0 ]; do
	case "$1" in
	-bin) BIN=$2; shift 2 ;;
	-config) CONFIG=$2; shift 2 ;;
	-snapshots) SNAPDIR=$2; shift 2 ;;
	-keep) KEEP=$2; shift 2 ;;
	-on-calendar) ONCALENDAR=$2; shift 2 ;;
	--test-interval) TESTINTERVAL=$2; shift 2 ;;
	*) usage ;;
	esac
done

[ "$(id -u)" = 0 ] || { echo 'root required' >&2; exit 1; }
[ -n "$BIN" ] && [ -n "$CONFIG" ] && [ -n "$SNAPDIR" ] || usage
[ -x "$BIN" ] || { echo "broker binary not executable: $BIN" >&2; exit 1; }
[ -f "$CONFIG" ] || { echo "host configuration missing: $CONFIG" >&2; exit 1; }
command -v systemctl >/dev/null || { echo 'systemd required' >&2; exit 1; }

cp "$(dirname "$0")/backup-host.sh" /usr/local/bin/tendril-backup-host.sh
chmod 755 /usr/local/bin/tendril-backup-host.sh

if [ -n "$TESTINTERVAL" ]; then
	TIMERLINE="OnBootSec=$TESTINTERVAL
OnUnitActiveSec=$TESTINTERVAL"
else
	TIMERLINE="OnCalendar=$ONCALENDAR
RandomizedDelaySec=15m
Persistent=true"
fi

cat > /etc/systemd/system/tendril-host-backup.service <<EOF
[Unit]
Description=Tendril broker snapshot (consistent online backup with retention)

[Service]
Type=oneshot
ExecStart=/usr/local/bin/tendril-backup-host.sh -bin $BIN -config $CONFIG -snapshots $SNAPDIR -keep $KEEP
EOF

cat > /etc/systemd/system/tendril-host-backup.timer <<EOF
[Unit]
Description=Scheduled Tendril broker snapshot

[Timer]
$TIMERLINE

[Install]
WantedBy=timers.target
EOF

systemctl daemon-reload
systemctl enable --now tendril-host-backup.timer
systemctl list-timers tendril-host-backup.timer --no-pager | head -2
