#!/usr/bin/env bash
# Cancellation contract drill (#8 rules, pinned as CI coverage).
# The product rule: cancellation is a REQUEST until termination is OBSERVED.
# Asserted against a live synthetic endpoint:
#   C1 cancel mid-run: POSIX termination is a SIGKILL to the whole process
#      group (no graceful-signal grace is promised on this platform - Windows
#      uses job objects), so the drill proves termination INDEPENDENTLY: the
#      grandchild sleep's recorded pid must stop existing, the completion
#      marker stays ABSENT, the terminal record reports observed stopped
#      (not unconfirmed), and the job closes cancelled with exactly ONE
#      invocation (never rerun);
#   C2 cancel before launch: a queued (accepted) job cancelled while a lead
#      job runs must close cancelled with ZERO invocations and zero side
#      effects (provable no-op);
#   C3 cancel on a terminal job: rejected with an exact status, not silence.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-cancel-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
T=$lab_T
export PATH=/opt/homebrew/bin:$PATH
mkdir -p "$D/ep" "$D/w"
W=$D/w
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
jstate(){ ./bin/tendril job -config "$D/client.json" -id "$1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null; }
wait_terminal(){ local s=""; for i in $(seq 1 25); do s=$(jstate "$1"); case "$s" in succeeded|failed|cancelled|timed_out|outcome_unknown) break;; esac; sleep 1; done; printf '%s' "$s"; }

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"cancel-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"cancel-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='cancel-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
ok "lab online: $DEVID"

submit(){ cat > "$D/req.$1.json" <<EOF
{"request_id":"$1","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","$2"],"timeout_ms":60000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/req.$1.json" -wait 300ms >"$D/j.$1.json" 2>"$D/j.$1.err" & }
jid_of(){ local id=""; for i in $(seq 1 30); do id=$(python3 -c "import json; print(json.load(open('$D/j.$1.json')).get('job_id',''))" 2>/dev/null); [ -n "$id" ] && break; sleep 0.2; done; echo "$id"; }
spawns(){ [ -f "$D/w/led.$1" ] && wc -l < "$D/w/led.$1" | tr -d ' ' || echo 0; }

# probe_pid classifies a pid WITHOUT conflating inspector failure with absence:
#   live:<stat>  - running (rc=0, non-empty stat, not zombie)
#   zombie       - dead, awaiting reap (rc=0, Z*) - counted as NOT running
#   gone         - established absence (rc!=0 AND empty stderr; a dead
#                  in-range pid behaves exactly this way on macOS and Linux)
#   inspector:*  - the probe itself misbehaved (rc!=0 with stderr, or rc=0
#                  with empty output) - NEVER treated as absence
probe_pid(){ local out err rc st
  out=$(ps -p "$1" -o stat= 2>"$D/w/ps.err"); rc=$?
  err=$(cat "$D/w/ps.err" 2>/dev/null)
  st=$(printf '%s' "$out" | tr -d '[:space:]')
  if [ -n "$err" ]; then printf 'inspector:%s' "$err"; return; fi
  if [ "$rc" -eq 0 ]; then
    case "$st" in Z*) printf 'zombie';; '') printf 'inspector:rc0-empty-output';; *) printf 'live:%s' "$st";; esac
    return
  fi
  printf 'gone'
}

# --- C1: cancel mid-run; termination must be OBSERVED, not assumed ---------
# The command backgrounds its sleep so the GRANDCHILD pid is recorded; the
# process-group kill must reach that too (sleep 30 outlives nothing - its pid
# must stop existing). 'completed' only exists if the command ran to the end.
# NOTE the escaped \$!: the call site double-quotes expand in the DRILL shell,
# which would replace $! with the drill's last background pid (the endpoint)
# instead of recording the grandchild pid on the ENDPOINT side.
submit c1 "echo s >> $D/w/led.c1; touch $D/w/spawned.c1; sleep 30 & echo \$! > $D/w/sleepid.c1; wait; echo completed >> $D/w/led.c1"
for i in $(seq 1 60); do [ -e "$D/w/spawned.c1" ] && break; sleep 0.25; done
[ -e "$D/w/spawned.c1" ] || fail "C1 job never spawned within 15s"
J1=$(jid_of c1); [ -n "$J1" ] || fail "C1 job id missing"
sleep 1
# Record and VALIDATE the grandchild pid, and observe it RUNNING before the
# cancel. This is what separates a genuine post-cancel absence from a broken
# inspector: the exact same probe is proven live first, so a later rc=1/empty
# is real death, not a ps that never worked. Review follow-up on #109.
for i in $(seq 1 20); do SLEEPID=$(cat "$D/w/sleepid.c1" 2>/dev/null); [ -n "$SLEEPID" ] && break; sleep 0.25; done
case "$SLEEPID" in ''|*[!0-9]*) fail "C1 grandchild pid marker missing or non-numeric (got '$SLEEPID') - cannot prove the inspector works";; esac
PRE=$(probe_pid "$SLEEPID")
case "$PRE" in
  live:*) ok "grandchild pid $SLEEPID observed RUNNING before cancel (state ${PRE#live:}) - inspector proven, process real" ;;
  *) fail "C1 grandchild pid $SLEEPID was not observed running before cancel ($PRE) - the post-cancel absence check would be unproven" ;;
esac
./bin/tendril cancel -config "$D/client.json" -id "$J1" > "$D/c1.cancel.json" 2>&1 || fail "C1 cancel verb failed: $(head -1 "$D/c1.cancel.json")"
ST1=$(wait_terminal "$J1")
[ "$ST1" = "cancelled" ] || fail "C1 state=$ST1 (want cancelled)"
[ "$(spawns c1)" = 1 ] || fail "C1 invocations=$(spawns c1) (want exactly 1; cancellation must not rerun)"
grep -q completed "$D/w/led.c1" 2>/dev/null && fail "C1 command completed despite cancellation"
TERMSTR=$(./bin/tendril job -config "$D/client.json" -id "$J1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print((json.load(sys.stdin).get('result') or {}).get('termination',''))")
printf '%s\n' "$TERMSTR" | grep -q "observed stopped" || fail "C1 termination not reported as observed (termination='$TERMSTR'; 'unconfirmed' would mean the contract broke)"
# Independent post-cancel confirmation, scoped to the RECORDED child pid:
# it was observed live above, so the same probe returning gone/zombie is an
# established death, while any inspector:* result fails LOUDLY instead of
# silently counting as absence. (Managed-parent/group-wide observation is
# not claimed - the endpoint's own "observed stopped" report covers the group.)
PRES=""; for i in $(seq 1 12); do PRES=$(probe_pid "$SLEEPID"); case "$PRES" in gone|zombie) break;; esac; sleep 0.5; done
case "$PRES" in
  gone)   ok "grandchild sleep (pid $SLEEPID) established absent after cancel (probe proven live first)" ;;
  zombie) ok "grandchild sleep (pid $SLEEPID) dead (zombie awaiting reap) after cancel" ;;
  inspector:*) fail "C1 pid inspector failed after cancel ($PRES) - absence NOT established, must not count as termination" ;;
  live:*) fail "C1 grandchild sleep (pid $SLEEPID) SURVIVED the cancellation (state ${PRES#live:})" ;;
  *) fail "C1 unclassified post-cancel probe result: $PRES" ;;
esac
ok "C1 cancel mid-run -> cancelled; recorded child pid proven live then established not-running, completion absent, termination observed, exactly one invocation"

# --- C2: cancel a queued (accepted) job: zero invocations, provable no-op ---
submit lead "echo s >> $D/w/led.lead; sleep 4"
sleep 1
submit c2 "echo s >> $D/w/led.c2; touch $D/w/spawned.c2; sleep 30"
sleep 1
J2=$(jid_of c2); [ -n "$J2" ] || fail "C2 job id missing"
[ ! -e "$D/w/spawned.c2" ] || fail "C2 was not provably pre-spawn when cancelled (runner raced)"
./bin/tendril cancel -config "$D/client.json" -id "$J2" >/dev/null 2>&1 || fail "C2 cancel verb failed"
ST2=$(wait_terminal "$J2")
[ "$ST2" = "cancelled" ] || fail "C2 state=$ST2 (want cancelled)"
[ "$(spawns c2)" = 0 ] || { cat "$D/w/led.c2" 2>/dev/null; fail "C2 queued job executed before cancel took effect (invocations=$(spawns c2))"; }
[ -e "$D/w/spawned.c2" ] && fail "C2 spawned marker exists despite pre-spawn cancel"
ok "C2 cancel before launch -> cancelled with zero invocations and zero side effects (provable no-op)"
# The review follow-up on #109: this window introduces NO crash or
# disconnect, so the untouched lead must actually SUCCEED - an
# outcome_unknown lead would mean the cancellation machinery disrupted
# unrelated work, which must not pass as "unaffected".
STL=$(wait_terminal "$(jid_of lead)")
[ "$STL" = "succeeded" ] || fail "lead job state=$STL after C2 cancel (want succeeded; outcome_unknown here means cancellation disturbed unrelated work)"
[ "$(spawns lead)" = 1 ] || fail "lead invocations=$(spawns lead) (want exactly 1)"
ok "lead job genuinely succeeded, exactly one invocation, unaffected by cancelling its queued sibling"

# --- C3: cancel on a terminal job: exact refusal, not silence ---------------
submit done1 "true"
J3=$(jid_of done1); STL3=$(wait_terminal "$J3")
[ "$STL3" = "succeeded" ] || fail "precondition: done1 state=$STL3"
# The documented API contract is IDEMPOTENT for terminal jobs: 200 with the
# job unchanged, not an error. Assert exactly that (and pin the adjacent
# 404 for unknown ids) - inventing a 409 the code never returns would be its
# own untruthful gate.
C3OUT=$(./bin/tendril cancel -config "$D/client.json" -id "$J3" 2>&1); rc=$?
[ "$rc" = 0 ] || fail "C3 cancel on a terminal job errored (want idempotent success): $C3OUT"
printf '%s\n' "$C3OUT" | python3 -c "import json,sys; j=json.load(sys.stdin); assert j.get('state')=='succeeded', j" || fail "C3 idempotent cancel changed the job state: $C3OUT"
ok "C3 cancel on terminal job: idempotent 200, state unchanged (succeeded)"
U404=$(./bin/tendril cancel -config "$D/client.json" -id "000000000000000000000000000000no" 2>&1); rc2=$?
[ "$rc2" -ne 0 ] || fail "C3 cancel of an unknown job returned success"
printf '%s\n' "$U404" | grep -qF "job not found" || fail "C3 unknown-id cancel did not report the exact 404 'job not found': $U404"
ok "C3 cancel of an unknown job: exact refusal (job not found)"

echo "CANCELATION-DRILL: cancellation observed as request->termination on all three windows"
