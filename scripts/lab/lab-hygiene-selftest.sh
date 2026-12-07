#!/usr/bin/env bash
# Verify owned-child cleanup against actual PID logs, with unrelated sentinels.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
BASE=$(mktemp -d "${TMPDIR:-/tmp}/tendril-hygiene-selftest.XXXXXXXX") || exit 1
BASE=$(cd "$BASE" && pwd -P) || exit 1
SENT_EP=""; SENT_H=""
cleanup(){
  for pid in "$SENT_EP" "$SENT_H"; do
    [ -n "$pid" ] || continue
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
}
trap cleanup EXIT
fail(){ echo "SELFTEST-FAIL: $1; logs retained at $BASE"; exit 1; }
ok(){ echo "ok: $1"; }
mkdir -p "$BASE/sentinel/bin"
bash -c 'exec -a "$0" sleep 600' "$BASE/sentinel/bin/tendril-endpoint" & SENT_EP=$!
bash -c 'exec -a "$0" sleep 600' "$BASE/sentinel/bin/tendril-host" & SENT_H=$!
SENT_FILE="$BASE/tendril-preexisting-drill.SENTINEL"
: > "$SENT_FILE"
assert_sentinels(){
  kill -0 "$SENT_EP" && kill -0 "$SENT_H" || fail "sentinel process was stopped"
  [ -f "$SENT_FILE" ] || fail "pre-existing sentinel file was removed"
}
assert_reaped(){
  [ -s "$1" ] || fail "no owned child was actually started"
  while read -r pid; do
    state=$(python3 "$T/scripts/lab/lab-observe.py" process "$pid") || fail "owned PID inspection failed"
    [ "$state" = absent ] || fail "owned child $pid survived cleanup"
  done < "$1"
}
assert_sentinels
TENDRIL_DRILL_PID_LOG="$BASE/success.pids" bash "$T/scripts/lab/execution-semantics-drill.sh" >"$BASE/success.log" 2>&1
rc=$?
[ "$rc" = 0 ] || { tail -5 "$BASE/success.log"; fail "execution drill failed"; }
assert_sentinels
assert_reaped "$BASE/success.pids"
ok "success cleanup reaped its recorded children and preserved unrelated sentinels"
TENDRIL_DRILL_FORCE_FAIL=2 TENDRIL_DRILL_PID_LOG="$BASE/failure.pids" bash "$T/scripts/lab/execution-semantics-drill.sh" >"$BASE/failure.log" 2>&1
rc=$?
[ "$rc" != 0 ] || fail "forced failure unexpectedly succeeded"
grep -qF 'forced mid-spawn failure' "$BASE/failure.log" || fail "failure occurred before the intended post-spawn boundary"
assert_sentinels
assert_reaped "$BASE/failure.pids"
ok "post-spawn failure cleanup reaped its recorded child and preserved unrelated sentinels"
echo "LAB-HYGIENE-SELFTEST: observed cleanup on success and post-spawn failure"
