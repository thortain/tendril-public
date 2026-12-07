#!/usr/bin/env bash
# Disposable restore/authority drill. Each restored copy gets a new broker
# identity; the endpoint must refuse it until an explicit authority transition.
# Retained journal records preserve their original IDs without re-execution.
set -eu
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-fence-drill
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
CIDR=$(lab_cidr)
lab_ports p1 p2 p3 p4
PORT1=${TENDRIL_DRILL_PORT:-$p1}; API1=${TENDRIL_DRILL_API:-$p2}
PORT2=$p3; API2=$p4
W=$D/w
mkdir -p "$D/ep" "$W"
cd "$T"
fail(){ echo "DRILL-FAIL: $1" >&2; exit 1; }
ok(){ echo "ok: $1"; }
ready(){
  local i
  for i in $(seq 1 40); do
    ./bin/tendril devices -config "$1" >/dev/null 2>&1 && return 0
    sleep 0.25
  done
  fail 'broker API did not become reachable'
}
stop_ep(){ kill "$EPID"; wait "$EPID" 2>/dev/null || true; }
configure_ep(){
  python3 - "$D/ep/endpoint.json" "$LISTEN_IP:$1" "$2" <<'PY'
import json,sys
p,addr,allow=sys.argv[1:]
c=json.load(open(p)); c['broker']=addr; c['allow_broker_change']=allow=='true'
with open(p,'w') as f: json.dump(c,f)
PY
}
start_ep(){ lab_start "$1" ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPID=$LAB_LAST_PID; }
fenced(){
  local i seen=0
  for i in $(seq 1 80); do
    if grep -q 'BROKER_IDENTITY_MISMATCH' "$D/$1.log"; then seen=1; break; fi
    sleep 0.25
  done
  [ "$seen" = 1 ] || fail 'changed authority was not observed being refused'
  lab_wait_device "$2" "$DEVID" lab offline || fail 'refused authority reports device online'
}
transition(){
  # Called only after this test observed and deliberately selected the new ID.
  stop_ep; configure_ep "$1" true; start_ep "$2-allow"
  lab_wait_device "$3" "$DEVID" lab online || fail 'explicit authority transition failed'
  [ "$(cat "$D/ep/state/broker-id")" = "$4" ] || fail 'new authority was not persisted'
  stop_ep; configure_ep "$1" false; start_ep "$2-bound"
  lab_wait_device "$3" "$DEVID" lab online || fail 'persisted authority failed with override removed'
}
request(){
  python3 - "$D/rq.$1.json" "$1" "$DEVID" "$W/spawnlog.$1" <<'PY'
import json,sys,shlex
p,rid,dev,ledger=sys.argv[1:]
with open(p,'w') as f:
    json.dump(dict(request_id=rid,device_id=dev,route='lab',profile='operator',operation='exec',executable='/bin/sh',args=['-c','echo r >> '+shlex.quote(ledger)],timeout_ms=5000),f)
PY
}
completed(){
  ./bin/tendril job -config "$1" -id "$2" -wait 10s | python3 -c 'import json,sys; j=json.load(sys.stdin); sys.exit(0 if j.get("state")=="succeeded" else 1)' || fail 'retained job is not succeeded'
}
once(){ [ "$(wc -l < "$W/spawnlog.$1" | tr -d ' ')" = 1 ] || fail 'command was not invoked exactly once'; }

./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$PORT1" -api "127.0.0.1:$API1" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null
ORIGINAL=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["broker_id"])' "$D/host/host.json")
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTA=$LAB_LAST_PID
ready "$D/client.json"
printf '{"name":"fence-lab","route":"lab","profile":"operator","capabilities":["exec"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null
python3 - "$D" "$LISTEN_IP:$PORT1" <<'PY'
import json,sys,os
d,addr=sys.argv[1:]; t=json.load(open(d+'/ticket.json'))
with open(d+'/ep/token.txt','w') as f: f.write(t['token'])
os.chmod(d+'/ep/token.txt',0o600)
with open(d+'/ep/endpoint.json','w') as f:
    json.dump(dict(broker=addr,server_name='tendril.test',name='fence-lab',route='lab',profile='operator',ca_file=d+'/host/ca.pem',cert_file=d+'/ep/cert.pem',key_file=d+'/ep/key.pem',token_file=d+'/ep/token.txt',state_dir=d+'/ep/state'),f)
PY
start_ep ep-original
DEVID=''
for i in $(seq 1 40); do
  DEVID=$(./bin/tendril devices -config "$D/client.json" | python3 -c 'import json,sys; print(next((x["device_id"] for x in json.load(sys.stdin) if x.get("name")=="fence-lab" and x.get("online") is True),""))')
  [ -n "$DEVID" ] && break
  sleep 0.25
done
[ -n "$DEVID" ] || fail 'endpoint never enrolled'
request pre
./bin/tendril submit -config "$D/client.json" -file "$D/rq.pre.json" -wait 10s > "$D/j.pre.json"
PREID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["job_id"])' "$D/j.pre.json")
completed "$D/client.json" "$PREID"; once pre
./bin/tendril-host backup -config "$D/host/host.json" -out "$D/snap.tar.gz" >/dev/null
stop_ep
kill "$HOSTA"; wait "$HOSTA" 2>/dev/null || true
./bin/tendril-host restore -in "$D/snap.tar.gz" -state "$D/r1" >/dev/null
./bin/tendril-host restore -in "$D/snap.tar.gz" -state "$D/r2" >/dev/null
python3 - "$D" "$LISTEN_IP:$PORT2" "$API1" "$API2" <<'PY'
import json,sys
d,addr,api1,api2=sys.argv[1:]
c=json.load(open(d+'/r2/host.json')); c['listen']=addr; c['api']='127.0.0.1:'+api2
with open(d+'/r2/host.json','w') as f: json.dump(c,f)
for name,side,port in [('c1','r1',api1),('c2','r2',api2)]:
    with open(d+'/'+name+'.json','w') as f:
        json.dump(dict(ca_file=d+'/'+side+'/ca.pem',token_file=d+'/'+side+'/client.token',url='https://127.0.0.1:'+port),f)
PY
BID1=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["broker_id"])' "$D/r1/host.json")
BID2=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["broker_id"])' "$D/r2/host.json")
[ -n "$ORIGINAL" ] && [ -n "$BID1" ] && [ -n "$BID2" ] && [ "$BID1" != "$BID2" ] && [ "$BID1" != "$ORIGINAL" ] && [ "$BID2" != "$ORIGINAL" ] || fail 'restores reused an installation identity'
lab_start r1 ./bin/tendril-host -config "$D/r1/host.json"
lab_start r2 ./bin/tendril-host -config "$D/r2/host.json"
ready "$D/c1.json"; ready "$D/c2.json"
start_ep ep-fence-r1
fenced ep-fence-r1 "$D/c1.json"
transition "$PORT1" ep-r1 "$D/c1.json" "$BID1"
lab_wait_device "$D/c2.json" "$DEVID" lab offline
ok 'first restore refused until explicit transition; binding persisted with override removed'
request stale
if ./bin/tendril submit -config "$D/c2.json" -file "$D/rq.stale.json" > "$D/stale.out" 2> "$D/stale.err"; then fail 'offline copy accepted immediate work'; fi
lab_observe cli-error 409 DEVICE_OFFLINE < "$D/stale.err"
[ ! -e "$W/spawnlog.stale" ] || fail 'offline copy executed work'
request live
./bin/tendril submit -config "$D/c1.json" -file "$D/rq.live.json" -wait 10s > "$D/j.live.json"
LIVEID=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["job_id"])' "$D/j.live.json")
completed "$D/c1.json" "$LIVEID"; once live
completed "$D/c1.json" "$PREID"; completed "$D/c2.json" "$PREID"; once pre
stop_ep; configure_ep "$PORT2" false; start_ep ep-fence-r2
fenced ep-fence-r2 "$D/c2.json"
transition "$PORT2" ep-r2 "$D/c2.json" "$BID2"
lab_wait_device "$D/c1.json" "$DEVID" lab offline
completed "$D/c2.json" "$LIVEID"
./bin/tendril submit -config "$D/c2.json" -file "$D/rq.live.json" -wait 5s > "$D/j.replayed.json"
python3 - "$D/j.replayed.json" "$LIVEID" <<'PY'
import json,sys
j=json.load(open(sys.argv[1]))
assert j['job_id']==sys.argv[2] and j['state']=='succeeded' and j['dispatch_state']=='recovered'
PY
once live; once pre
ok 'second restore fenced; original post-snapshot job ID and result recovered without re-execution'
echo 'FENCE-DRILL: distinct authorities, explicit transitions and retained journal replay verified'
echo 'limit: an operator can deliberately permit another authority; this is not a distributed consensus protocol.'
