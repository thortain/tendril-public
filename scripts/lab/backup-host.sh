#!/bin/sh
# Snapshot a running Tendril broker and prune old snapshots.
# Safe under a timer: the broker stays online (consistent SQLite VACUUM INTO),
# each snapshot is 0600, and retention keeps the newest N plus whatever the
# run just created.
set -eu

BIN=''
CONFIG=''
SNAPDIR=''
KEEP=7

usage() {
	echo 'usage: backup-host.sh -bin tendril-host -config host.json -snapshots DIR [-keep N]' >&2
	exit 2
}

while [ $# -gt 0 ]; do
	case "$1" in
	-bin) BIN=$2; shift 2 ;;
	-config) CONFIG=$2; shift 2 ;;
	-snapshots) SNAPDIR=$2; shift 2 ;;
	-keep) KEEP=$2; shift 2 ;;
	*) usage ;;
	esac
done

[ -n "$BIN" ] && [ -n "$CONFIG" ] && [ -n "$SNAPDIR" ] || usage
case "$KEEP" in (*[!0-9]* | '') echo 'keep must be a positive integer' >&2; exit 2 ;; esac
[ "$KEEP" -ge 1 ] || { echo 'keep must be at least 1' >&2; exit 2; }
[ -x "$BIN" ] || { echo "broker binary not executable: $BIN" >&2; exit 1; }
[ -f "$CONFIG" ] || { echo "host configuration missing: $CONFIG" >&2; exit 1; }

umask 077
mkdir -p "$SNAPDIR"
chmod 700 "$SNAPDIR"
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
OUT="$SNAPDIR/tendril-$STAMP.tar.gz"
"$BIN" -config "$CONFIG" backup -out "$OUT"

# Retention: newest N snapshots survive, everything else in the namespace
# is removed. A crashed previous run leaves at most one extra file behind.
cd "$SNAPDIR"
ls -1t tendril-*.tar.gz 2>/dev/null | tail -n +"$((KEEP + 1))" | while IFS= read -r stale; do
	rm -f -- "$stale"
done
echo "snapshot: $OUT (keeping $KEEP newest)"
