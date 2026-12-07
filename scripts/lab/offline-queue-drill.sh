#!/usr/bin/env bash
# Offline-queue and admission rules drill (#8 offline queue rules + quotas
# surface, #7 durability of queued work, #4 capability grants).
# Pins, against live components:
#   W1 offline submit WITHOUT the queue flag -> exact 409 DEVICE_OFFLINE;
#   W2 queued work SURVIVES a broker restart: submitted while the endpoint
#      was down, broker then restarted, and after reconnection the same job
#      id runs exactly ONCE and succeeds (durability of queued work, not
#      just of already-dispatched work);
#   W3 queue TTL expiry is a provable no-op: the endpoint's durable ledger
#      closes the redispatched job expired with "execution did not start"
#      and ZERO invocations - it must not silently run late;
#   W4 capability admission happens BEFORE offline handling: an exec request
#      to an enrolled device without the exec capability is refused with the
#      exact PERMISSION_DENIED even though that device is offline too.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-offline-queue-drill || exit 1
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
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }
n_of(){ local x; x=$(spawns "$1"); case "$x" in ''|*[!0-9]*) x=0;; esac; echo "$x"; }
spawns(){ [ -f "$W/led.$1" ] && wc -l < "$W/led.$1" | tr -d ' ' || echo 0; }
jstate(){ ./bin/tendril job -config "$D/client.json" -id "$1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null; }
jerr(){ ./bin/tendril job -config "$D/client.json" -id "$1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print((json.load(sys.stdin).get('result') or {}).get('error',''))" 2>/dev/null; }
wait_terminal(){ local s=""; for i in $(seq 1 30); do s=$(jstate "$1"); case "$s" in succeeded|failed|cancelled|timed_out|expired|outcome_unknown) break;; esac; sleep 1; done; printf '%s' "$s"; }
api_up(){ for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }
online_now(){ local v=""; for i in $(seq 1 40); do v=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((str(bool(x.get('online'))) for x in ds if x.get('name')=='oq-lab'),''))" 2>/dev/null); [ "$v" = "True" ] && return 0; sleep 0.5; done; return 1; }

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api never up"
printf '{"name":"oq-lab","route":"lab","profile":"operator","capabilities":["exec","files.read"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"oq-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='oq-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
ok "lab online: $DEVID"

kill_endpoint(){ [ -n "${EPPID:-}" ] && { kill -9 "$EPPID" 2>/dev/null || true; wait "$EPPID" 2>/dev/null || true; }; }
restart_host(){ kill -9 "$HOSTPID" 2>/dev/null || true; wait "$HOSTPID" 2>/dev/null || true; sleep 0.5; lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID; api_up || fail "api not back after broker restart"; }
submitq(){ local tag=$1 ttl=${2:-} qo=${3:-true}; cat > "$D/req.$tag.json" <<EOF
{"request_id":"$tag","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo s >> $W/led.$tag; touch $W/spawned.$tag"],"timeout_ms":60000,"queue_if_offline":$qo$( [ -n "$ttl" ] && printf ',"queue_ttl_ms":%s' "$ttl" )}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/req.$tag.json" -wait 100ms > "$D/j.$tag.json" 2>"$D/j.$tag.err"; }
jid(){ python3 -c "import json; print(json.load(open('$D/j.$1.json')).get('job_id',''))" 2>/dev/null; }

# --- W4 (run first, endpoint online): capability refusal wins over offline ---
printf '{"name":"oq-files","route":"lab2","profile":"operator","capabilities":["files.read"]}' > "$D/spec2.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec2.json" -out "$D/ticket2.json" >/dev/null || fail "enroll files-only device"
# A device only enters the device view once its certificate has been issued
# on first connect, so briefly connect it, then take it back offline - the
# admission precedence being tested (capability before reachability) is then
# demonstrated against a KNOWN offline device.
mkdir -p "$D/ep2"
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket2.json')))
open(os.path.join(d,'ep2','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep2','token.txt'),0o600)
PY
cat > "$D/ep2/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"oq-files","route":"lab2","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep2/cert.pem","key_file":"$D/ep2/key.pem","token_file":"$D/ep2/token.txt","state_dir":"$D/ep2/state"}
EOF
lab_start ep2 ./bin/tendril-endpoint -config "$D/ep2/endpoint.json"; EP2PID=$LAB_LAST_PID
ON2=""; for i in $(seq 1 30); do ON2=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((str(bool(x.get('online'))) for x in ds if x.get('name')=='oq-files'),''))"); [ "$ON2" = "True" ] && break; sleep 0.5; done
[ "$ON2" = "True" ] || fail "files-only device never came online to establish its certificate"
kill -9 "$EP2PID" 2>/dev/null || true; wait "$EP2PID" 2>/dev/null || true
DEV2=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='oq-files'),''))")
[ -n "$DEV2" ] || fail "files-only device row missing after connect"
lab_wait_device "$D/client.json" "$DEV2" lab2 offline || fail "files-only endpoint was not observed offline"
cat > "$D/req.cap.json" <<EOF
{"request_id":"cap1","device_id":"$DEV2","route":"lab2","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","true"],"timeout_ms":5000}
EOF
CAP=$(./bin/tendril submit -config "$D/client.json" -file "$D/req.cap.json" -wait 100ms 2>&1); rc=$?
[ "$rc" -ne 0 ] || fail "capability admission accepted exec on a files.read-only device (never dispatched an endpoint): $CAP"
printf '%s\n' "$CAP" | lab_observe cli-error 403 PERMISSION_DENIED || fail "capability refusal status/token mismatch"
ok "W4 exec on files.read-only device: exact PERMISSION_DENIED (grants enforced independent of reachability)"

# --- W1: offline without queue flag: exact 409 -------------------------------
kill_endpoint
lab_wait_device "$D/client.json" "$DEVID" lab offline || fail "endpoint was not observed offline"
submitq now "" false; rc=$?
out=$(cat "$D/j.now.err")
[ "$rc" -ne 0 ] || fail "offline submit without the queue flag was accepted: $out"
printf '%s\n' "$out" | lab_observe cli-error 409 DEVICE_OFFLINE || fail "offline refusal status/token mismatch"
[ "$(n_of now)" = 0 ] || viol "W1 DEVICE_OFFLINE submit still executed"
ok "W1 offline submit without queue_if_offline: exact 409 DEVICE_OFFLINE, zero invocations"

# --- W2: queued while endpoint down + BROKER RESTART: runs exactly once -----
submitq q1 "" true || fail "queued submit (202 expected): $(head -1 "$D/j.q1.err")"
QJID=$(jid q1); [ -n "$QJID" ] || fail "queued job id missing"
ST=$(jstate "$QJID"); [ "$ST" = "queued" ] || fail "offline submit with the flag: state=$ST (want queued)"
restart_host
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
online_now || fail "endpoint did not re-register after broker restart"
ST2=$(wait_terminal "$QJID")
[ "$ST2" = "succeeded" ] || fail "queued job across broker restart: state=$ST2 (want succeeded)"
[ "$(n_of q1)" = 1 ] || viol "queued job across broker restart invoked $(n_of q1) times (want exactly 1 - no double dispatch, no rerun)"
ok "W2 queued work survived the broker restart: same id $QJID ran exactly once and succeeded"

# --- W3: queue TTL expiry is a provable no-op -------------------------------
kill_endpoint
lab_wait_device "$D/client.json" "$DEVID" lab offline || fail "TTL endpoint was not observed offline"
submitq q2 1500 true || fail "ttl queued submit: $(head -1 "$D/j.q2.err")"
QJID2=$(jid q2); [ -n "$QJID2" ] || fail "ttl queued job id missing"
sleep 3
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
online_now || fail "endpoint did not re-register for the ttl window"
ST3=$(wait_terminal "$QJID2")
[ "$ST3" = "expired" ] || fail "TTL-elapsed queued job: state=$ST3 (want expired - late execution would be the bug)"
E3=$(jerr "$QJID2")
printf '%s\n' "$E3" | grep -qF "DEADLINE_EXPIRED" || fail "expired record lost its reason token: $E3"
[ "$(n_of q2)" = 0 ] || viol "TTL-expired queued job executed anyway (invocations=$(n_of q2)) - expiry must be a provable no-op"
[ ! -e "$W/spawned.q2" ] && ok "W3 TTL expiry: expired + DEADLINE_EXPIRED reason + ZERO invocations (provable no-op)" || viol "TTL-expired job created its spawn marker"

echo "OFFLINE-QUEUE-DRILL: offline refusal, queued-through-broker-restart durability, TTL no-op, capability precedence all pinned"
