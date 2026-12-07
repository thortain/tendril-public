#!/usr/bin/env bash
# Security-boundaries drill (#4 rehearsal; dev host, disposable lab only).
#
# Rehearses the "full wrong-target/capability and synthetic secret-marker
# matrix" half of #4's remaining gate with synthetic identities:
#   listener boundaries: the broker API is loopback-only and the device
#     listener binds the private lab address - never a wildcard;
#   wrong target: unknown device_id rejected at submit;
#   capability rejection: an exec-only endpoint rejects files.read with an
#     explicit error, while accepting exec;
#   profile rejection: a request under an ungranted profile is refused;
#   anonymous API: no credential -> rejected;
#   enrollment token lifecycle: single use (second enroll with the same
#     ticket is refused);
#   secret markers on disk: private keys and token files are owner-only.
# Windows-side service identity and firewall scope stay evidence for the
# pilot hosts; what this script proves is the protocol/filesystem contract.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-sec-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
export PATH=/opt/homebrew/bin:$PATH
mkdir -p "$D/ep1" "$D/ep2" "$D/w"
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
perm(){ stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null; }

./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "${CIDR:-${LISTEN_IP%.*}.0/24}" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
enroll(){ # $1 spec file, $2 out token file
  ./bin/tendril enroll -config "$D/client.json" -file "$1" -out "$2" >/dev/null || return 1; }
mkep(){ # $1 labdir-ignored  $2 dir  $3 name  $4 ticket
  python3 - "$D" "$2" "$3" "$4" <<'PY'
import json,sys,os
d,dir_,name,tick=sys.argv[1:5]
t=json.load(open(tick))
open(os.path.join(dir_,'token.txt'),'w').write(t['token']); os.chmod(os.path.join(dir_,'token.txt'),0o600)
json.dump({"broker":open(d+'/brokeraddr.txt').read(),"server_name":"tendril.test","name":name,"route":"lab","profile":"operator",
 "ca_file":d+'/host/ca.pem',"cert_file":dir_+'/cert.pem',"key_file":dir_+'/key.pem',"token_file":dir_+'/token.txt',"state_dir":dir_+'/state'},open(dir_+'/endpoint.json','w'))
PY
}
printf '%s' "$LISTEN_IP:$LISTEN_PORT" > "$D/brokeraddr.txt"
printf '{"name":"sec-full","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec1.json"
enroll "$D/spec1.json" "$D/t1.json" || fail "enroll full"
mkep "$D" "$D/ep1" sec-full "$D/t1.json"
lab_start ep1 ./bin/tendril-endpoint -config "$D/ep1/endpoint.json"
printf '{"name":"sec-exec","route":"lab","profile":"operator","capabilities":["exec"]}' > "$D/spec2.json"
enroll "$D/spec2.json" "$D/t2.json" || fail "enroll exec-only"
mkep "$D" "$D/ep2" sec-exec "$D/t2.json"
lab_start ep2 ./bin/tendril-endpoint -config "$D/ep2/endpoint.json"
FULL=""; EXECONLY=""
for i in $(seq 1 30); do
  FULL=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='sec-full' and x.get('online')),''))")
  EXECONLY=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='sec-exec' and x.get('online')),''))")
  [ -n "$FULL" ] && [ -n "$EXECONLY" ] && break; sleep 1
done
[ -n "$FULL" ] && [ -n "$EXECONLY" ] || fail "endpoints never came online (full=$FULL exec-only=$EXECONLY)"
ok "two synthetic endpoints online: full-scope and exec-only"

# --- listener boundaries -----------------------------------------------------
# NB: lsof truncates COMMAND to 9 characters ("tendril-h"); filter loosely.
LISTS=$( (lsof -nP -iTCP -sTCP:LISTEN 2>/dev/null || true) | grep -i tendril || true)
[ -n "$LISTS" ] || fail "no tendril-host listener lines from lsof"
if echo "$LISTS" | grep -qE '(\*|0\.0\.0\.0|\[::\]):[0-9]'; then
  fail "broker listens on a wildcard address: $LISTS"
fi
echo "$LISTS" | grep -q "127.0.0.1:$API_PORT" || fail "client API not bound loopback"
echo "$LISTS" | grep -q "$LISTEN_IP:$LISTEN_PORT" || fail "device listener not on the private lab address"
ok "listeners: API loopback-only (127.0.0.1:${API_PORT}), device listener private (${LISTEN_IP}:${LISTEN_PORT}), no wildcard bind"

# --- anonymous API ------------------------------------------------------------
# N2: a "rejection" is only meaningful if the endpoint is REACHABLE first, or
# a downed API (connection refused) would look like a clean 401. So: prove the
# authenticated control call returns 200, THEN require the anonymous call to be
# refused at the auth layer with HTTP 401 specifically - never a socket error.
python3 - "$D" "$API_PORT" <<'PY' || fail "anonymous API check did not behave exactly as specified"
import json,sys,ssl,urllib.request,urllib.error
d,port=sys.argv[1],int(sys.argv[2])
tok=open(json.load(open(d+'/client.json'))['token_file']).read().strip()
ctx=ssl.create_default_context(cafile=d+'/host/ca.pem')
def call(auth):
    h={'Host':'tendril.test'}
    if auth: h['Authorization']='Bearer '+tok
    return urllib.request.urlopen(urllib.request.Request(f'https://127.0.0.1:{port}/v1/devices',headers=h),timeout=5,context=ctx)
try:
    r=call(True)
    if r.status!=200:
        print(f'REACHABILITY: authenticated control call returned HTTP {r.status}, want 200'); sys.exit(1)
except Exception as e:
    print(f'REACHABILITY: authenticated control call failed ({type(e).__name__}: {e}); the API is not up, so an anonymous "rejection" would be vacuous'); sys.exit(1)
try:
    r=call(False)
    print(f'unexpected success for anonymous call (HTTP {r.status})'); sys.exit(1)
except urllib.error.HTTPError as e:
    if e.code!=401:
        print(f'anonymous call returned HTTP {e.code}, want exactly 401'); sys.exit(1)
    print('ok: anonymous API call refused with HTTP 401 (after proving the authenticated endpoint is reachable)')
except Exception as e:
    print(f'anonymous call raised {type(e).__name__}: {e}; want HTTP 401 from a reachable endpoint, not a transport error'); sys.exit(1)
PY

# --- wrong target --------------------------------------------------------------
cat > "$D/rq.badtarget.json" <<EOF
{"request_id":"badtarget","device_id":"ffffffffffffffffffffffffffffffff","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","exit 0"],"timeout_ms":5000}
EOF
err=$(./bin/tendril submit -config "$D/client.json" -file "$D/rq.badtarget.json" -wait 2s 2>&1 >/dev/null); rc=$?
[ $rc -ne 0 ] || fail "submit to unknown device_id accepted"
printf '%s' "$err" | lab_observe cli-error 403 PERMISSION_DENIED || fail "wrong-target refusal was not HTTP 403 PERMISSION_DENIED"
ok "wrong target rejected at submit: $(echo "$err" | head -1)"

# --- capability rejection -------------------------------------------------------
cat > "$D/rq.cap.json" <<EOF
{"request_id":"capcheck","device_id":"$EXECONLY","route":"lab","profile":"operator","operation":"files.read","path":"$D/client.json","args":[],"timeout_ms":5000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.cap.json" -wait 8s >"$D/cap.out" 2>"$D/cap.err"; rc=$?
[ "$rc" -ne 0 ] || fail 'capability request accepted'
lab_observe cli-error 403 PERMISSION_DENIED < "$D/cap.err" || fail 'capability refusal was not HTTP 403 PERMISSION_DENIED'
ok 'exec-only endpoint refuses files.read at admission'
cat > "$D/rq.capok.json" <<EOF
{"request_id":"capok","device_id":"$EXECONLY","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","exit 0"],"timeout_ms":5000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.capok.json" -wait 8s >"$D/capok.out" 2>"$D/capok.err"
st=$(python3 -c "import json; print(json.load(open('$D/capok.out')).get('state',''))" 2>/dev/null)
if [ "$st" != succeeded ]; then fail "granted capability failed: state=$st err=$(python3 -c "import json; print((json.load(open('$D/capok.out')).get('result') or {}).get('error',''))" 2>/dev/null) stderr=$(head -1 "$D/capok.err")"; fi
ok "same endpoint still accepts its granted capability (exec -> succeeded)"

# --- profile rejection -----------------------------------------------------------
cat > "$D/rq.prof.json" <<EOF
{"request_id":"profcheck","device_id":"$FULL","route":"lab","profile":"intruder","operation":"exec","executable":"/bin/sh","args":["-c","exit 0"],"timeout_ms":5000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.prof.json" -wait 8s >"$D/prof.out" 2>"$D/prof.err"; rc=$?
[ "$rc" -ne 0 ] || fail 'ungranted profile accepted'
lab_observe cli-error 403 PERMISSION_DENIED < "$D/prof.err" || fail 'profile refusal was not HTTP 403 PERMISSION_DENIED'
ok 'ungranted execution profile refused at admission'

# --- claimed enrollment token cannot re-admit -----------------------------------------
# The CLAIMED ticket must not admit a second endpoint: point a third endpoint at
# the consumed ticket and watch it fail to enroll (a fresh issuing of tickets for
# new specs is separate and expected).
mkdir -p "$D/ep3"
python3 - "$D" <<'PY'
import json,sys
d=sys.argv[1]; t=json.load(open(d+'/t1.json'))
open(d+'/ep3/token.txt','w').write(t['token']); import os; os.chmod(d+'/ep3/token.txt',0o600)
json.dump({"broker":open(d+'/brokeraddr.txt').read(),"server_name":"tendril.test","name":"sec-full","route":"lab","profile":"operator",
 "ca_file":d+'/host/ca.pem',"cert_file":d+'/ep3/cert.pem',"key_file":d+'/ep3/key.pem',"token_file":d+'/ep3/token.txt',"state_dir":d+'/ep3/state'},open(d+'/ep3/endpoint.json','w'))
PY
lab_start ep3 ./bin/tendril-endpoint -config "$D/ep3/endpoint.json"
EP3PID=$LAB_LAST_PID
denied=0
for i in $(seq 1 40); do
  if grep -qF 'enrollment already used' "$D/ep3.log"; then denied=1; break; fi
  sleep 0.25
done
[ "$denied" = 1 ] || fail 'consumed token did not produce the exact enrollment refusal'
[ ! -e "$D/ep3/cert.pem" ] || fail 'consumed ticket produced a second certificate'
lab_wait_device "$D/client.json" "$FULL" lab online || fail 'original enrolled device disappeared'
./bin/tendril devices -config "$D/client.json" | python3 -c 'import json,sys; rows=[d for d in json.load(sys.stdin) if d.get("name")=="sec-full"]; assert len(rows)==1' || fail 'consumed token created another registry entry'
ok 'consumed ticket refused exactly; original device retained and no second certificate/registry entry'
kill -9 "$EP3PID" 2>/dev/null || true

# --- secret markers on disk ---------------------------------------------------------
bad=""
# Enrollment DELETES a consumed token file and drops the config reference, so
# "absent after enrollment" is the correct end state, not a failure.
for f in "$D/host/ca.key" "$D/host/server.key" "$D/host/client.token" "$D/host/host.json" "$D/ep1/key.pem" "$D/ep2/key.pem" "$D/client.json"; do
  if [ ! -e "$f" ]; then bad="$bad $f(missing)"; continue; fi
  pm=$(perm "$f")
  if [ "$pm" != "600" ] && [ "$pm" != "400" ]; then bad="$bad $f($pm)"; fi
done
gone=""
for f in "$D/ep1/token.txt" "$D/ep2/token.txt"; do [ ! -e "$f" ] && gone="$gone $(basename "$(dirname "$f")")/token.txt"; done
[ -z "$bad" ] || fail "loose permissions on secret files:$bad"
[ ! -e "$D/ep1/token.txt" ] && [ ! -e "$D/ep2/token.txt" ] || fail "consumed enrollment token file retained"
ok "secret files owner-only (CA key, server key, operator token, configs, endpoint keys, client.json all 600); consumed enrollment tokens deleted:$gone"
sdperm=$(perm "$D/host")
[ "$sdperm" = "700" ] || [ "$sdperm" = "500" ] || fail "broker state dir is group/other-accessible: $sdperm"
ok "broker state directory itself is owner-only ($sdperm)"
bad=""
for f in "$D/host/host.db" "$D/host/host.db-wal" "$D/host/host.db-shm"; do
  if [ -e "$f" ]; then pm=$(perm "$f"); [ "$pm" = "600" ] || bad="$bad $f($pm)"; fi
done
[ -z "$bad" ] && ok "broker job/registry database files host.db WAL and shm are themselves owner-only 600, not merely inside an owner-only directory" || fail "job database loose permissions: $bad (job output must not depend on directory permissions alone)"

echo "SECURITY-BOUNDARIES-DRILL: listener scope, target/capability/profile refusals, single-use tokens and on-disk permissions verified against the dev-host broker"
echo "note: Windows service identity and firewall scope for the real broker remain pilot-host evidence; this script rehearses the protocol/filesystem contract with synthetic identities."
