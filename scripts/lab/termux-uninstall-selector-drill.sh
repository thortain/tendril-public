#!/usr/bin/env bash
# Termux uninstall selector drill (#12 uninstall half, pre-live gate).
# The 29 October Android acceptance record flagged the old broad
# `pkill -f 'tendril-endpoint -config'` hazard; a follow-up review flagged
# that a SUBSTRING match is still not exact ownership. This drill rehearses
# the uninstall script against native-argv fixtures and pins four classes:
#   A  the targeted installation's endpoint dies;
#   B  a sibling installation (different home, same binary shape) SURVIVES;
#   C  the SAME binary with a longer config path (`config.json.other`)
#      SURVIVES (substring would match, equality does not);
#   D  an unrelated shell command quoting the entire intended command line
#      SURVIVES (substring would match, anchoring does not);
# plus file semantics: binaries/boot entry removed, state retained by
# default, --remove-state the only state-ending path.
# Fixtures are compiled native binaries so their argv matches the real
# launcher's exec shape (a shebang script would carry an interpreter prefix
# and would force the production matcher to stay broad). Runner-shell
# rehearsal only - live emulator uninstall acceptance stays open.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-termux-uninstall-drill || exit 1
D=$SCRATCH
T=$lab_T
export PATH=/opt/homebrew/bin:$PATH
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
alive(){ kill -0 "$1" 2>/dev/null; }

# One native sentinel binary, copied into each installation's bin path.
mkdir -p "$D/sentinel"
cat > "$D/sentinel/main.go" <<'GO'
package main

import "time"

func main() { for { time.Sleep(5 * time.Second) } }
GO
( cd "$D/sentinel" && printf 'module sentinel\n\ngo 1.22\n' > go.mod && go build -o "$D/sentinel/tendril-sentinel" . ) || fail "sentinel build"
mkdir -p "$D/sentinel2"
cat > "$D/sentinel2/main.go" <<'GO'
package main

import (
	"os/signal"
	"syscall"
	"time"
)

func main() {
	// SIGTERM-stubborn fixture: uninstall must refuse rather than delete
	// files under a still-running endpoint.
	signal.Ignore(syscall.SIGTERM)
	for { time.Sleep(5 * time.Second) }
}
GO
( cd "$D/sentinel2" && printf 'module sentinel2\n\ngo 1.22\n' > go.mod && go build -o "$D/sentinel2/tendril-sentinel" . ) || fail "stubborn sentinel build"

mk_home(){ local h=$1
  mkdir -p "$h/.local/bin" "$h/.local/share/tendril" "$h/.termux/boot"
  cp "$D/sentinel/tendril-sentinel" "$h/.local/bin/tendril-endpoint"
  cp "$D/sentinel/tendril-sentinel" "$h/.local/bin/tendril-tray"
  cp "$D/sentinel/tendril-sentinel" "$h/.local/bin/tendril-updater"
  chmod 700 "$h/.local/bin/tendril-endpoint"
  printf '{}\n' > "$h/.local/share/tendril/config.json"
  printf 'keep-me\n' > "$h/.local/share/tendril/identity.key"
  printf '{}' > "$h/.local/share/tendril/config.json.other"
  printf '#!/bin/sh\nexec true\n' > "$h/.local/bin/start-tendril"
  printf '#!/bin/sh\n"$HOME/.local/bin/start-tendril" &\n' > "$h/.termux/boot/10-tendril"
  printf '#!/bin/sh\nexec true\n' > "$h/.local/bin/start-tendril-tray"
  printf '#!/bin/sh\n"$HOME/.local/bin/start-tendril-tray" &\n' > "$h/.termux/boot/11-tendril-tray"
  chmod 700 "$h/.local/bin/start-tendril" "$h/.termux/boot/10-tendril"
}
mk_home "$D/homeA"
mk_home "$D/homeB"
printf '{"presence_file":"%s/.local/share/tendril/presence.json"}\n' "$D/homeA" > "$D/homeA/.local/share/tendril/config.json"

command -v pkill >/dev/null 2>&1 && command -v pgrep >/dev/null 2>&1 || fail 'required process tools unavailable; uninstall was not tested'

lab_start epA "$D/homeA/.local/bin/tendril-endpoint" -config "$D/homeA/.local/share/tendril/config.json"
PA=$LAB_LAST_PID
lab_start trayA "$D/homeA/.local/bin/tendril-tray" -status-file "$D/homeA/.local/share/tendril/presence.json" -state-dir "$D/homeA/.local/share/tendril/dashboard"
PT=$LAB_LAST_PID
lab_start updaterA "$D/homeA/.local/bin/tendril-updater" -config "$D/homeA/.local/share/tendril/updater/config.json"
PU=$LAB_LAST_PID
lab_start trayDecoy "$D/homeA/.local/bin/tendril-tray" -status-file "$D/homeA/.local/share/tendril/presence.json.other" -state-dir "$D/homeA/.local/share/tendril/dashboard"
PTD=$LAB_LAST_PID
lab_start epB "$D/homeB/.local/bin/tendril-endpoint" -config "$D/homeB/.local/share/tendril/config.json"
PB=$LAB_LAST_PID
# Decoy C: same A binary, config path with a suffix (substring trap).
lab_start epC "$D/homeA/.local/bin/tendril-endpoint" -config "$D/homeA/.local/share/tendril/config.json.other"
PC=$LAB_LAST_PID
# Decoy D: a long-running process whose argv CARRIES the whole intended line
# as one data argument (an unrelated wrapper logging the command). Shells
# exec-optimize single-command -c strings away, which would make a
# "# comment" decoy vacuous - the carrier must be a real process holding the
# text in its argv.
INTENDED="$D/homeA/.local/bin/tendril-endpoint -config $D/homeA/.local/share/tendril/config.json"
lab_start epD "$D/sentinel/tendril-sentinel" "guard: $INTENDED"
PD=$LAB_LAST_PID
sleep 1
alive "$PA" || fail "A endpoint not running before uninstall"
alive "$PT" && alive "$PTD" || fail 'native companion fixtures not running'
alive "$PB" || fail "B endpoint not running before uninstall"
alive "$PC" || fail "decoy C not running before uninstall"
alive "$PD" || fail "decoy D not running before uninstall"
# The decoys must genuinely match the OLD hazard class: prove D's command
# line literally contains the intended command (else the decoy tests nothing).
ps -o args= -p "$PD" 2>/dev/null | grep -qF -- "$INTENDED" || fail "decoy D does not contain the intended command line - fixture is vacuous"
ok "four processes running: target, sibling-home, same-binary-longer-config, quoted-text decoy"

HOME="$D/homeA" bash "$T/scripts/android/uninstall-termux.sh" > "$D/uninstall.out" 2>"$D/uninstall.err" || { cat "$D/uninstall.err"; fail "uninstall exited non-zero"; }

A_DEAD=no; for i in $(seq 1 10); do alive "$PA" || { A_DEAD=yes; break; }; sleep 0.5; done
[ "$A_DEAD" = yes ] || fail "targeted installation's endpoint survived its own uninstall"
alive "$PT" && fail 'targeted native companion survived uninstall'
alive "$PU" && fail 'updater survived uninstall and could revive the endpoint'
alive "$PTD" || fail 'unrelated companion with another status file was stopped'
alive "$PB" || fail "UNOWNED PROCESS KILLED: sibling installation's endpoint (pid $PB) was stopped"
alive "$PC" || fail "OVER-BROAD SELECTION: same binary with config.json.other (pid $PC) was stopped - substring match, not equality"
alive "$PD" || fail "OVER-BROAD SELECTION: unrelated command quoting the intended line (pid $PD) was stopped - unanchored match"
ok "exact ownership: target stopped; sibling home, longer-config decoy and quoted-text decoy all untouched"

[ ! -e "$D/homeA/.local/bin/tendril-endpoint" ] || fail "endpoint binary not removed"
[ ! -e "$D/homeA/.local/bin/start-tendril" ] || fail "launcher not removed"
[ ! -e "$D/homeA/.termux/boot/10-tendril" ] || fail "boot entry not removed"
for f in .termux/boot/11-tendril-tray .local/bin/start-tendril-tray .local/bin/tendril-tray; do
  [ ! -e "$D/homeA/$f" ] || fail 'native companion file not removed'
done
[ -e "$D/homeA/.local/share/tendril/config.json" ] || fail "default uninstall deleted retained state (config.json)"
[ -e "$D/homeA/.local/share/tendril/identity.key" ] || fail "default uninstall deleted retained state (identity.key)"
[ -f "$D/homeA/.local/share/tendril/companion/paused" ] || fail 'native recovery was not paused before removal'
[ ! -e "$D/homeA/.local/bin/tendril-updater" ] || fail 'updater binary was not removed'
grep -q "state retained" "$D/uninstall.out" || fail "retention message missing"
[ -e "$D/homeB/.local/bin/tendril-endpoint" ] || fail "sibling installation's files were touched"
ok "default uninstall removed binaries/boot entry and retained runtime state"

lab_start epB2 "$D/homeB/.local/bin/tendril-endpoint" -config "$D/homeB/.local/share/tendril/config.json"
sleep 0.5
HOME="$D/homeB" bash "$T/scripts/android/uninstall-termux.sh" --remove-state > "$D/uninstallB.out" 2>&1 || fail "uninstall --remove-state exited non-zero"
[ ! -e "$D/homeB/.local/share/tendril" ] || fail "--remove-state kept the runtime directory"
ok "--remove-state is the explicit path that deletes state and ends enrollment"

# --- stop-before-delete CONFIRMATION: a SIGTERM-stubborn endpoint -----------
# A third installation whose endpoint ignores SIGTERM: the uninstall must
# refuse (non-zero) with an explicit reason and delete NOTHING, rather than
# racing a live endpoint.
mk_home "$D/homeC"
cp "$D/sentinel2/tendril-sentinel" "$D/homeC/.local/bin/tendril-endpoint"
chmod 700 "$D/homeC/.local/bin/tendril-endpoint"
lab_start epC2 "$D/homeC/.local/bin/tendril-endpoint" -config "$D/homeC/.local/share/tendril/config.json"
PC2=$LAB_LAST_PID
sleep 1
alive "$PC2" || fail "stubborn endpoint not running"
set +e
HOME="$D/homeC" bash "$T/scripts/android/uninstall-termux.sh" > "$D/uninstallC.out" 2>"$D/uninstallC.err"
RC=$?
set -e
[ "$RC" -ne 0 ] || { kill -9 "$PC2" 2>/dev/null; fail "stubborn endpoint: uninstall exited 0 despite the endpoint surviving SIGTERM"; }
grep -qiE "not confirmed|refusing" "$D/uninstallC.err" || { cat "$D/uninstallC.err"; fail "stubborn refusal carried no explicit reason"; }
alive "$PC2" || fail "stubborn endpoint was killed anyway (expected SIGTERM-ignoring survival)"
[ -e "$D/homeC/.local/bin/tendril-endpoint" ] || fail "stubborn refusal still deleted the endpoint binary"
[ -e "$D/homeC/.termux/boot/10-tendril" ] || fail "stubborn refusal still deleted the boot entry"
kill -9 "$PC2" 2>/dev/null || true
ok "stop confirmed before delete: SIGTERM-stubborn endpoint -> explicit refusal, nothing deleted"

# A stuck companion is also a stop-before-delete failure; the endpoint must
# not be removed just because the companion used a different executable.
mk_home "$D/homeTray"
cp "$D/sentinel2/tendril-sentinel" "$D/homeTray/.local/bin/tendril-tray"
lab_start trayStubborn "$D/homeTray/.local/bin/tendril-tray" -status-file "$D/homeTray/.local/share/tendril/presence/endpoint.json" -state-dir "$D/homeTray/.local/share/tendril/dashboard"
PTS=$LAB_LAST_PID
sleep 0.5
if HOME="$D/homeTray" bash "$T/scripts/android/uninstall-termux.sh" > "$D/uninstallTray.out" 2>&1; then fail 'stubborn companion allowed deletion'; fi
alive "$PTS" || fail 'stubborn companion killed without an escalation policy'
[ -e "$D/homeTray/.local/bin/tendril-endpoint" ] && [ -e "$D/homeTray/.local/bin/tendril-tray" ] && [ -e "$D/homeTray/.termux/boot/11-tendril-tray" ] || fail 'stubborn companion refusal deleted files'
kill -9 "$PTS" 2>/dev/null || true

# A missing inspector and an inspector returning error status are not proof
# of absence. Use a private PATH, never replace the system tools.
mk_home "$D/homeTools"
BASH_BIN=$(command -v bash)
mkdir "$D/tools"
ln -s "$(command -v sed)" "$D/tools/sed"
if HOME="$D/homeTools" PATH="$D/tools" "$BASH_BIN" "$T/scripts/android/uninstall-termux.sh" > "$D/missing.out" 2>&1; then fail 'missing tools allowed deletion'; fi
grep -q STOP_UNVERIFIED "$D/missing.out" || fail 'missing-tool refusal reason absent'
printf '#!/bin/sh\nexit 2\n' > "$D/tools/pgrep"
printf '#!/bin/sh\nexit 0\n' > "$D/tools/pkill"
chmod 700 "$D/tools/pgrep" "$D/tools/pkill"
if HOME="$D/homeTools" PATH="$D/tools" "$BASH_BIN" "$T/scripts/android/uninstall-termux.sh" > "$D/inspector.out" 2>&1; then fail 'inspection error allowed deletion'; fi
grep -q STOP_UNVERIFIED "$D/inspector.out" || fail 'inspection-error refusal reason absent'
[ -e "$D/homeTools/.local/bin/tendril-endpoint" ] && [ -e "$D/homeTools/.local/bin/tendril-tray" ] && [ -e "$D/homeTools/.local/share/tendril/identity.key" ] || fail 'unverified stop deleted files'
ok 'native companion, stubborn-process and failed-inspector paths preserve ownership and state'

echo "TERMUX-UNINSTALL-DRILL: equality-based ownership, decoy resistance, confirmed stop and state-retention semantics all pinned"
