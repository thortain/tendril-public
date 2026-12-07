#!/usr/bin/env bash
# JOB-03 crash-boundary drill (dev host, disposable lab only).
#
# Exercises the three endpoint-crash windows around a job with an observable
# side effect and a spawn ledger:
#   A  crash BEFORE the command ever spawns   (job in broker/endpoint before launch)
#   B  crash WHILE the command runs           (journal says running)
#   C  broker stopped while work runs; crash endpoint AFTER its terminal
#      record is durable but still unacknowledged
# Invariants asserted per window:
#   - the spawn ledger shows EXACTLY ONE invocation ever (never re-executed);
#   - B closes as outcome_unknown and the endpoint never respawns it;
#   - C ends succeeded through journal replay, with retained output;
#   - A fails RESTART_BEFORE_LAUNCH with zero invocations.
# Honest classification: an attempt that lands in a different window than
# targeted is recorded where it landed, not re-labelled; the summary states
# coverage. Windows are endpoint-side crashes (SIGKILL). Broker-restart
# windows were drilled separately (see the issue's progress notes).
# Note (OS reality, not a defect): in B the already-spawned shell child
# outlives the SIGKILLed endpoint and may still write its completion marker
# from the orphan process. The invariant is that the ENDPOINT never invokes
# the command again; the spawn ledger — not the ledger file contents — is the
# oracle for that.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# resolve to a PHYSICAL path: tendril init refuses state dirs whose path
# crosses a symlink (macOS /var -> /private/var would otherwise fail here).
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-crash-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
export PATH=/opt/homebrew/bin:$PATH
W=$D/w
mkdir -p "$D" "$W" "$D/ep"
if [ -e "$D/client.json" ]; then echo "drill scratch $D already holds a lab; remove it or set TENDRIL_DRILL_DIR elsewhere"; exit 1; fi

cleanup(){ lab_cleanup; }

cd "$T" || exit 1
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || { echo "init failed"; exit 1; }
lab_start broker ./bin/tendril-host -config "$D/host/host.json"
BP=$LAB_LAST_PID
for i in $(seq 1 40); do curl -sk -o /dev/null "https://127.0.0.1:$API_PORT/v1/devices" && break; sleep 0.25; done

cat > "$D/spec.json" <<EOF
{"name":"crash-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}
EOF
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || { echo "enroll failed"; exit 1; }
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"crash-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF

# Ownership model: every start first kills the PREVIOUS tracked instance by
# its recorded pid (a displaced old process must never linger and quietly run
# the next window under a different crash-timing assumption) - no pattern kill.
kill_endpoint(){ local P; P=$(cat "$D/ep.pid" 2>/dev/null); [ -n "$P" ] || return 0; kill -9 "$P" 2>/dev/null || true; wait "$P" 2>/dev/null || true; }
online_now(){ ./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(any(x.get('name')=='crash-lab' and x.get('online') for x in ds))" 2>/dev/null; }
start_endpoint(){ kill_endpoint; sleep 0.3; lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; echo "$LAB_LAST_PID" > "$D/ep.pid"; for i in $(seq 1 40); do [ "$(online_now)" = True ] && return 0; sleep 0.25; done; echo "endpoint never re-registered after restart" >&2; return 1; }

start_endpoint || exit 1
DEVID=""
for i in $(seq 1 30); do
  DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='crash-lab' and x.get('online')),''))")
  [ -n "$DEVID" ] && break; sleep 1
done
[ -n "$DEVID" ] || { echo "device never came online"; exit 1; }
echo "lab online: device $DEVID"

submit(){ req="$1"; shift; dur="$1";
  cat > "$D/req.$req.json" <<EOF
{"request_id":"$req","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo s >> $W/spawnlog.$req; echo side >> $W/ledger.$req 2>/dev/null; mkdir $W/spawned.$req; sleep $dur; echo done >> $W/ledger.$req; touch $W/exited.$req; echo finout"],"timeout_ms":60000}
EOF
  ./bin/tendril submit -config "$D/client.json" -file "$D/req.$req.json" -wait 1s >"$D/j.$req.json" 2>"$D/j.$req.err" &
}
# The submit HTTP wait can be interrupted by the deliberate broker stop.
# The endpoint's durable accepted record independently retains that same ID.
jobid(){
  local id="" i
  for i in $(seq 1 30); do
    id=$(python3 - "$D" "$1" <<'PY'
import json,pathlib,sys
d=pathlib.Path(sys.argv[1]); rid=sys.argv[2]
rows=[json.loads(p.read_text()) for p in (d/'ep/state/journal').glob('*.json')]
rows=[j for j in rows if j['request']['request_id']==rid]
if len(rows)==1: print(rows[0]['job_id'])
else:
    try: print(json.loads((d/('j.'+rid+'.json')).read_text()).get('job_id',''))
    except (OSError,ValueError): pass
PY
)
    [ -n "$id" ] && break
    sleep 0.2
  done
  echo "$id"
}
job_state(){ jid=$(jobid "$1"); [ -n "$jid" ] || return 1; ./bin/tendril job -config "$D/client.json" -id "$jid" -wait 1s 2>/dev/null | python3 -c "import json,sys; j=json.load(sys.stdin); print(j.get('state',''))" 2>/dev/null; }
spawns(){ [ -f "$W/spawnlog.$1" ] && wc -l < "$W/spawnlog.$1" | tr -d ' ' || echo 0; }

journal_state(){
  python3 - "$D/ep/state/journal" "$1" <<'PY'
import json,pathlib,sys
rows=[json.loads(p.read_text()) for p in pathlib.Path(sys.argv[1]).glob('*.json')]
rows=[j for j in rows if j['request']['request_id']==sys.argv[2]]
if len(rows)!=1: sys.exit(1)
print(rows[0]['state'])
PY
}

passA=""; passB=""; passC=""; notes=""
# Invariant violations are FATAL and distinct from timing misses (N2): a
# duplicate execution, a rerun of an accepted-never-spawned job, or a lost
# output means the endpoint broke its crash contract, and re-running the
# window cannot be allowed to paper over that. Only "the window was not
# actually entered" (runner beat us to the crash) is retryable.
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; cleanup; exit 1; }
n_of(){ local x; x=$(spawns "$1"); case "$x" in ''|*[!0-9]*) x=0;; esac; echo "$x"; }
# Window A (crash AFTER journaling accept, BEFORE spawn): the runner executes
# jobs one at a time, so a second submit stays journal-state "accepted" while
# the first is mid-flight. Crashing while that is true must fail the queued
# job CLOSED with RESTART_BEFORE_LAUNCH and ZERO invocations (never executed
# is provable and safe — the caller can retry deliberately), while the
# in-flight job closes outcome_unknown.
for attempt in 1 2 3; do
  req="A${attempt}b"; lead="A${attempt}a"
  start_endpoint || exit 1
  sleep 1
  cat > "$D/req.$lead.json" <<EOF
{"request_id":"$lead","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","sleep 5"],"timeout_ms":60000}
EOF
  ./bin/tendril submit -config "$D/client.json" -file "$D/req.$lead.json" -wait 100ms >"$D/j.$lead.json" 2>"$D/j.$lead.err"
  submit "$req" 5
  accepted=0
  for i in $(seq 1 20); do
    if [ "$(journal_state "$req")" = accepted ]; then accepted=1; break; fi
    sleep 0.1
  done
  # Freeze this owned endpoint before reading the decisive journal snapshot.
  # Marker absence alone cannot distinguish never received from accepted.
  kill -STOP "$(cat "$D/ep.pid")" || viol 'could not freeze the test endpoint'
  if [ "$accepted" != 1 ] || [ "$(journal_state "$req")" != accepted ] || [ "$(journal_state "$lead")" != running ]; then
    notes="$notes A$attempt: accepted/running boundary missed; retried\n"
    kill_endpoint
    continue
  fi
  [ ! -e "$W/spawned.$req" ] || viol 'accepted journal record already has an invocation marker'
  kill_endpoint
  start_endpoint || exit 1
  st=""; for i in $(seq 1 20); do st=$(job_state "$req"); case "$st" in succeeded|failed|outcome_unknown|cancelled) break;; esac; sleep 1; done
  lst=""; for i in $(seq 1 10); do lst=$(job_state "$lead"); case "$lst" in outcome_unknown|succeeded|failed|cancelled) break;; esac; sleep 1; done
  n=$(n_of "$req")
  errtxt=$(jid=$(jobid "$req"); [ -n "$jid" ] && ./bin/tendril job -config "$D/client.json" -id "$jid" -wait 1s 2>/dev/null | python3 -c "import json,sys; print((json.load(sys.stdin).get('result') or {}).get('error',''))" 2>/dev/null)
  # We already proved this job was NOT spawned before the crash, so ANY
  # invocation after restart is a rerun the endpoint must never perform.
  [ "$n" -le 1 ] || viol "A$attempt: queued job invoked $n times (duplicate execution)"
  [ "$n" -eq 0 ] || viol "A$attempt: accepted-never-spawned job executed after restart (n=$n) - the endpoint reran work it should have failed closed"
  [ -e "$W/ledger.$req" ] && viol "A$attempt: accepted-never-spawned job produced side effects (ledger present)"
  if [ "$st" = "failed" ] && [ "${errtxt#RESTART_BEFORE_LAUNCH}" != "$errtxt" ] && [ "$lst" = "outcome_unknown" ]; then
    passA=1; notes="$notes A$attempt: accepted-never-spawned job failed closed with RESTART_BEFORE_LAUNCH, zero invocations, no side effects; in-flight job closed outcome_unknown\n"
  else
    # n==0 and no side effects, but the terminal/lead state did not match the
    # expected close: a timing miss on the lead, not a contract break (the
    # rerun/side-effect invariants above already held), so retry.
    notes="$notes A$attempt: queued-job state=$st error='$errtxt'; lead state=$lst (timing miss, retried)\n"
  fi
done

for attempt in 1 2 3; do
  [ -f "$W/spawned.B$attempt" ] || true
  req="B$attempt"
  start_endpoint || exit 1
  submit "$req" 5
  for i in $(seq 1 50); do [ -e "$W/spawned.$req" ] && break; sleep 0.1; done
  if [ -e "$W/spawned.$req" ]; then
    sleep 0.4   # command is inside its 5s sleep: definitely mid-run
    kill_endpoint
    start_endpoint || exit 1
    st=""; for i in $(seq 1 20); do st=$(job_state "$req"); case "$st" in outcome_unknown|succeeded|failed) break;; esac; sleep 1; done
    n=$(n_of "$req")
    [ "$n" -le 1 ] || viol "B$attempt: mid-run job invoked $n times after restart (duplicate execution)"
    if [ "$st" = "outcome_unknown" ] && [ "$n" = "1" ]; then
      passB=1; notes="$notes B$attempt: mid-run crash -> outcome_unknown, spawnledger=1 (no re-invocation)\n"
    elif [ "$st" = "succeeded" ] && [ "$n" = "1" ]; then
      # The contract forbids closing a mid-run job as succeeded: the endpoint
      # must not re-observe a child it lost. That is a break, not bad timing.
      viol "B$attempt: mid-run crash closed as succeeded - the endpoint re-observed (or reran to completion) a job it crashed mid-flight"
    else
      notes="$notes B$attempt: mid-run crash but state=$st spawnledger=$n (timing miss, retried)\n"
    fi
  fi
done

# Isolate the terminal-record/ack boundary by stopping only this drill's broker.
# The endpoint keeps the running child alive across transport disconnection.
req=C1
submit "$req" 2
for i in $(seq 1 30); do [ -e "$W/spawned.$req" ] && break; sleep 0.1; done
[ -e "$W/spawned.$req" ] || viol 'C: workload never started'
kill "$BP" || viol 'C: could not stop test broker'
wait "$BP" 2>/dev/null || true
for i in $(seq 1 50); do [ "$(journal_state "$req")" = succeeded ] && break; sleep 0.1; done
python3 - "$D/ep/state/journal" "$req" <<'PY' || viol 'C: no durable unacknowledged terminal record with output'
import base64,json,pathlib,sys
rows=[json.loads(p.read_text()) for p in pathlib.Path(sys.argv[1]).glob('*.json')]
j=next(j for j in rows if j['request']['request_id']==sys.argv[2])
assert j['state']=='succeeded' and j.get('acked_seq',0)<j['record_seq']
assert b'finout' in base64.b64decode(j['result']['stdout'],validate=True)
PY
kill_endpoint
lab_start broker ./bin/tendril-host -config "$D/host/host.json"; BP=$LAB_LAST_PID
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
start_endpoint || exit 1
st=""; for i in $(seq 1 20); do st=$(job_state "$req"); [ "$st" = succeeded ] && break; sleep 0.25; done
n=$(n_of "$req")
[ "$n" = 1 ] || viol "C: terminal job invoked $n times"
[ "$st" = succeeded ] || viol "C: durable terminal record did not replay: $st"
jid=$(jobid "$req")
./bin/tendril job -config "$D/client.json" -id "$jid" -wait 1s | python3 -c 'import json,sys,base64; j=json.load(sys.stdin); assert j["state"]=="succeeded" and b"finout" in base64.b64decode(j["result"]["stdout"],validate=True)' || viol 'C: retained output missing from replayed terminal result'
passC=1; notes="$notes C: durable unacknowledged terminal replayed as succeeded with retained output; invocation ledger=1\n"

echo "---- summary ----"
printf '%b' "$notes"
echo "coverage: A=${passA:-no} B=${passB:-no} C=${passC:-no}"
cleanup
if [ -n "$passA" ] && [ "$passB" = "1" ] && [ -n "$passC" ]; then echo "CRASH-BOUNDARY-DRILL: all three windows observed with single-invocation invariant"; exit 0; else echo "CRASH-BOUNDARY-DRILL: partial coverage (see notes; re-run or tune timing)"; exit 2; fi
