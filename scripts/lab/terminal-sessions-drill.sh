#!/usr/bin/env bash
# Terminal sessions drill (#10 interactive terminals, POSIX PTY relay path).
# This automated drill complements the existing interactive observations. The contract
# states plainly that they are "deliberately not durable: they exist only
# while the client polls and the device stream lives", and that geometry
# follows the client while attached. This rehearses that against a live
# endpoint through the REST surface the CLI uses.
#   T1 an interactive round trip: open, see output, type a command whose
#      output CANNOT be terminal echo (S-$(expr 6 * 7) -> S-42), then resize
#      and prove the shell itself reports the new geometry (stty size),
#      then close - and no orphan PTY child is left under the endpoint;
#   T2 a device without the terminal capability is refused with the exact
#      PERMISSION_DENIED (grants enforced before any PTY work);
#   T3 an offline device is refused with the exact DEVICE_OFFLINE token that
#      says sessions need a live ready stream;
#   T6 the relay table ceiling: closed-but-undrained sessions fill it, the
#      refusal carries the accounting, and a poller draining one entry admits
#      new work; T5 the broker's relay capacity accounting: in_use tracks table entries,
#      awaiting_drain is the closed-but-undrained part, and the CLI reports the
#      same numbers as the API rather than its own arithmetic;
#   T7 a slow poller sheds output and nothing else: the discard counter is
#      reported identically by the poll reply, the live list and the CLI,
#      the queue never exceeds its bound, and the next command still runs;
#   T8 operator close retains its slot until observed termination and drain;
#   T9 periodic idle cleanup kills the PTY shell and its background job without
#      requiring a new session to be opened, then preserves the idle reason;
#   T4/T10 device loss preserves the final reason for API and CLI pollers and
#      never resumes terminal input after reconnect.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-terminal-sessions-drill || exit 1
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
mkdir -p "$D/ep" "$D/ep2"
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }
ok(){ echo "ok: $1"; }
api_up(){ for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }
wait_online(){ local name=$1 want=${2:-True} got=""
  for i in $(seq 1 30); do got=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((str(bool(x.get('online'))) for x in ds if x.get('name')=='$name'),''))"); [ "$got" = "$want" ] && return 0; sleep 1; done
  [ "$got" = "$want" ]; }
dev_id(){ ./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='$1'),''))"; }

# Small REST client for the session surface (same auth as the CLI). JSON
# byte fields travel base64, exactly as Go encodes []byte.
cat > "$D/sess.py" <<'PY'
import base64, json, ssl, sys, urllib.error, urllib.parse, urllib.request
d, port = sys.argv[1], sys.argv[2]
cfg = json.load(open(d + '/client.json'))
tok = open(cfg['token_file']).read().strip()
base = 'https://127.0.0.1:%s' % port
ctx = ssl.create_default_context(cafile=d + '/host/ca.pem')

def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data, method=method,
        headers={'Authorization': 'Bearer ' + tok, 'Host': 'tendril.test',
                 'Content-Type': 'application/json'})
    try:
        with urllib.request.urlopen(req, context=ctx, timeout=40) as r:
            raw = r.read().decode()
        return r.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read().decode()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {'error': raw}

cmd = sys.argv[3]
if cmd == 'open':
    st, b = call('POST', '/v1/sessions', {'device_id': sys.argv[4], 'route': sys.argv[5],
        'profile': sys.argv[6], 'cols': int(sys.argv[7]), 'rows': int(sys.argv[8])})
    print(st, b.get('session_id', b.get('error', '')))
elif cmd == 'poll':
    st, b = call('GET', '/v1/sessions/%s/poll?wait=%s' % (urllib.parse.quote(sys.argv[4]), urllib.parse.quote(sys.argv[5])))
    frames = [{'op': f.get('op', ''), 'exit': f.get('exit', 0), 'error': f.get('error', ''),
               'data': base64.b64decode(f.get('data') or '').decode('utf-8', 'replace')}
              for f in (b.get('frames') or [])]
    # Keep the error token: a 404 body must survive this helper's shaping,
    # otherwise the drill loses the very machine token it asserts on. The shed
    # counter must survive it for the same reason - the product shipped that bug
    # in its own client, so a shaping helper that drops it proves nothing here.
    print(st, json.dumps({'closed': bool(b.get('closed', False)), 'frames': frames, 'error': b.get('error', ''), 'dropped': int(b.get('dropped_output') or 0), 'reason': b.get('reason', '')}))
elif cmd == 'act':
    op = sys.argv[5]
    payload = {}
    if op == 'input':
        payload = {'data': base64.b64encode(sys.argv[6].encode()).decode()}
    elif op == 'resize':
        payload = {'cols': int(sys.argv[6]), 'rows': int(sys.argv[7])}
    st, b = call('POST', '/v1/sessions/%s/%s' % (urllib.parse.quote(sys.argv[4]), op), payload)
    print(st, b.get('session_id', b.get('error', '')))
elif cmd == 'capacity':
    st, b = call('GET', '/v1/sessions/capacity')
    print(st, json.dumps(b))
elif cmd == 'list':
    st, b = call('GET', '/v1/sessions')
    print(st, json.dumps([s.get('session_id') or s.get('id') or '' for s in b.get('sessions', [])]))
elif cmd == 'listfull':
    st, b = call('GET', '/v1/sessions')
    print(st, json.dumps(b.get('sessions', [])))
PY

grep -c "base64" "$D/sess.py" >/dev/null || fail "session helper patch did not apply"

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api never up"

python3 - "$D" <<'PY'
import json, os, sys
d = sys.argv[1]
specs = [("term-lab", "lab", ["exec", "terminal", "files.read"]), ("tux-lab", "lab2", ["files.read"])]
os.makedirs(d + "/ep", exist_ok=True); os.makedirs(d + "/ep2", exist_ok=True)
json.dump({"specs": [s[0] for s in specs]}, open(d + "/specnames.json", "w"))
for name, route, caps in specs:
    json.dump({"name": name, "route": route, "profile": "operator", "capabilities": caps},
              open("%s/spec-%s.json" % (d, name), "w"))
PY
for name in term-lab tux-lab; do
  ./bin/tendril enroll -config "$D/client.json" -file "$D/spec-$name.json" -out "$D/ticket-$name.json" >/dev/null || fail "enroll $name"
done
python3 - "$D" <<'PY'
import json, os, sys
d = sys.argv[1]
for name, sub in (("term-lab", "ep"), ("tux-lab", "ep2")):
    t = json.load(open("%s/ticket-%s.json" % (d, name)))
    open("%s/%s/token.txt" % (d, sub), "w").write(t["token"])
    os.chmod("%s/%s/token.txt" % (d, sub), 0o600)
PY
mkcfg(){ cat > "$2/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"$1","route":"$3","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$2/cert.pem","key_file":"$2/key.pem","token_file":"$2/token.txt","state_dir":"$2/state"}
EOF
}
mkcfg term-lab "$D/ep" lab
mkcfg tux-lab "$D/ep2" lab2
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
lab_start ep2 ./bin/tendril-endpoint -config "$D/ep2/endpoint.json"; EP2PID=$LAB_LAST_PID
wait_online term-lab || fail "terminal endpoint never online"
wait_online tux-lab || fail "files-only endpoint never online"
DEVID=$(dev_id term-lab); DEV2=$(dev_id tux-lab)
[ -n "$DEVID" ] && [ -n "$DEV2" ] || fail "device rows missing"
ok "lab online: terminal device $DEVID, files-only device $DEV2"

sess(){ python3 "$D/sess.py" "$D" "$API_PORT" "$@"; }
# Capacity figures are read through one helper. Fifteen inline parsers each were a
# fresh chance to mis-name a JSON key, and one already did: SessionStatus serializes
# Outstanding as outstanding_output_frames, and a lookup of "outstanding" defaulted to
# zero - which made a queue-bound assertion pass against nothing. A single helper means
# a wrong key is wrong in every window at once, loudly, instead of quietly in one.
capget(){ printf '%s' "$1" | python3 -c 'import json,sys; print(json.load(sys.stdin).get(sys.argv[1],-1))' "$2"; }

# --- T1: interactive round trip, geometry, close hygiene ---------------------
read -r ST SID < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] && [ -n "$SID" ] && [ "$SID" != "None" ] || fail "T1 session open refused: $ST $SID"
# Fixture self-check for the orphan detector: while a session is attached the
# endpoint MUST have a PTY child, otherwise the later "no children" assertion
# would be vacuous on a host where the endpoint never spawns anything.
KIDS_OPEN=""
for i in $(seq 1 40); do
  KIDS_OPEN=$(lab_observe children "$EPPID") || fail "could not inspect attached PTY children"
  [ -n "$KIDS_OPEN" ] && break
  sleep 0.1
done
[ -n "$KIDS_OPEN" ] || fail "no PTY child was observed while the session was attached"
ok "PTY child PIDs recorded while attached"
ACC=""
for i in $(seq 1 20); do
  R=$(sess poll "$SID" 2s)
  ACC="$ACC$(printf '%s' "$R" | tail -c +4 | python3 -c "import json,sys; print(''.join(f['data'] for f in json.loads(sys.stdin.read())['frames']), end='')")"
  [ -n "$ACC" ] && break
done
[ -n "$ACC" ] || fail "T1 no initial terminal output after 20 polls (timing window never entered)"
# Input whose result cannot be terminal echo: the shell must actually run it.
# Arithmetic expansion, no glob metacharacters: an interactive shell (the
# endpoint honours the user's login shell) would word-split a bare '*' and
# the transcript would then carry the failure, not a false pass.
sess act "$SID" input 'echo S-$((6+36))'$'\r' >/dev/null
RAN=no
for i in $(seq 1 20); do
  R=$(sess poll "$SID" 2s)
  ACC="$ACC$(printf '%s' "$R" | tail -c +4 | python3 -c "import json,sys; print(''.join(f['data'] for f in json.loads(sys.stdin.read())['frames']), end='')")"
  if printf '%s' "$ACC" | grep -q 'S-42'; then RAN=yes; break; fi
done
[ "$RAN" = yes ] || { printf '%s' "$ACC" > "$D/t1.transcript"; fail "T1 executed command never produced S-42 (input reached the PTY but no execution observed); transcript: $(tr -d '\r' < "$D/t1.transcript" | tr '\n' '|' | tail -c 400)"; }
ok "T1 round trip: typed line executed by the remote shell (S-42, not echo)"
# Geometry follows the client while attached: resize, then ask the shell.
read -r RST RID < <(sess act "$SID" resize 100 40)
[ "$RST" = "200" ] || fail "T1 resize refused: $RST $RID"
sess act "$SID" input 'stty size'$'\r' >/dev/null
GEO=no
for i in $(seq 1 20); do
  R=$(sess poll "$SID" 2s)
  ACC="$ACC$(printf '%s' "$R" | tail -c +4 | python3 -c "import json,sys; print(''.join(f['data'] for f in json.loads(sys.stdin.read())['frames']), end='')")"
  if printf '%s' "$ACC" | grep -qE '40[[:space:]]+100'; then GEO=yes; break; fi
done
[ "$GEO" = yes ] || viol "T1 resize did not reach the PTY (shell never reported 40 100): geometry is decorative"
ok "T1 resize 100x40 reached the PTY: the shell itself reports 40 100"
read -r CST CID < <(sess act "$SID" close)
[ "$CST" = "200" ] || fail "T1 close refused: $CST $CID"
DONE=no
for i in $(seq 1 20); do
  R=$(sess poll "$SID" 2s)
  STATE=$(printf '%s' "$R" | lab_observe session-state) || fail "T1 poll did not provide a valid session state"
  if [ "$STATE" = closed ]; then DONE=yes; break; fi
done
[ "$DONE" = yes ] || fail "T1 closed session never reported a close to the poller"
LIST=$(sess list) || fail "T1 session list request failed"
printf '%s' "$LIST" | lab_observe session-absent "$SID" || fail "T1 session absence not observed"
# Inspect both the endpoint's current children and the recorded PTY PIDs,
# including a recorded child that has been reparented. Inspector errors fail.
ORPH=no
for i in $(seq 1 20); do
  KIDS=$(lab_observe children "$EPPID") || fail "child inspector failed after close"
  REMAINING=no
  for pid in $KIDS_OPEN; do
    STATE=$(lab_observe process "$pid") || fail "recorded PTY inspector failed"
    [ "$STATE" = present ] && REMAINING=yes
  done
  [ -z "$KIDS" ] && [ "$REMAINING" = no ] && { ORPH=yes; break; }
  sleep 0.5
done
[ "$ORPH" = yes ] || viol "a recorded PTY child or current endpoint child survived close"
ok "T1 close removed the recorded PTY children; no current children remain"

wait_draining(){
  local expected=$1 actual
  for _ in $(seq 1 50); do
    read -r code capbody < <(sess capacity)
    [ "$code" = 200 ] || fail 'capacity unavailable during close'
    actual=$(capget "$capbody" awaiting_drain)
    [ "$actual" = "$expected" ] && return 0
    sleep 0.1
  done
  fail "endpoint termination was not observed (awaiting_drain=$actual, expected=$expected)"
}

# --- T5: relay capacity accounting -------------------------------------------
# Why an operator's session list can look shorter than a "table full" refusal:
# closing a terminal does NOT release its slot until a poller observes the
# close. in_use counts table entries; awaiting_drain is the part that is no
# longer a live shell. This rehearses that distinction live instead of trusting
# the unit test.
capnums(){ printf '%s' "$1" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['capacity'], d['in_use'], d['awaiting_drain'], d['available'], d['idle_timeout_seconds'])" 2>/dev/null; }
CAPJSON=$(./bin/tendril sessions -config "$D/client.json" -capacity 2>"$D/cap.err")
[ -n "$CAPJSON" ] || fail "T5 capacity read refused: $(head -1 "$D/cap.err")"
BASE=$(capnums "$CAPJSON")
[ -n "$BASE" ] || fail "T5 capacity response unreadable: $CAPJSON"
set -- $BASE; CAP=$1; INUSE0=$2; AWAIT0=$3; AVAIL0=$4; IDLE0=$5
[ "$CAP" -ge 1 ] || viol "capacity reported $CAP: the relay would accept no session, yet T1 opened one"
[ "$AVAIL0" = "$((CAP-INUSE0))" ] || viol "capacity arithmetic disagrees: available=$AVAIL0 but capacity-in_use=$((CAP-INUSE0))"
[ "$AWAIT0" -le "$INUSE0" ] || viol "awaiting_drain=$AWAIT0 exceeds in_use=$INUSE0 at baseline"
ok "T5a baseline readable: capacity $CAP, in_use $INUSE0, awaiting_drain $AWAIT0, available $AVAIL0, idle ${IDLE0}s"
RAW=$(sess capacity | tail -c +4)
[ "$(capnums "$RAW")" = "$BASE" ] || viol "the raw API and the CLI report different capacity (CLI $BASE | API $(capnums "$RAW"))"
# Readiness is a claim about a real broker process, not only about the
# portable waiting helper: the signal must fire during an actual start.
grep -q "listeners ready: device " "$D/host.log" 2>/dev/null \
  || fail "T5b the running broker never announced listener readiness: $(tail -c 300 "$D/host.log" 2>/dev/null)"
grep -q "client API 127.0.0.1:" "$D/host.log" 2>/dev/null \
  || fail "T5b the readiness announcement omitted the loopback client API"
ok "T5b sessions -capacity matches GET /v1/sessions/capacity field for field: the CLI is a transport, not a second accounting"
read -r ST SID2 < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] && [ -n "$SID2" ] && [ "$SID2" != "None" ] || fail "T5 second session open refused: $ST $SID2"
MID=$(capnums "$(./bin/tendril sessions -config "$D/client.json" -capacity)"); set -- $MID
[ "$2" = "$((INUSE0+1))" ] || viol "opening a live session left in_use=$2, want $((INUSE0+1))"
[ "$3" = "$AWAIT0" ] || viol "a live shell was counted as awaiting drain ($3, want $AWAIT0)"
ok "T5c a live shell takes exactly one slot and is not counted as awaiting drain"
read -r CST CID2 < <(sess act "$SID2" close)
[ "$CST" = "200" ] || fail "T5 close refused: $CST $CID2"
wait_draining "$((AWAIT0+1))"
HOLD=$(capnums "$(./bin/tendril sessions -config "$D/client.json" -capacity)"); set -- $HOLD
[ "$2" = "$((INUSE0+1))" ] || viol "the slot was released before any poller observed the close (in_use=$2)"
[ "$3" = "$((AWAIT0+1))" ] || viol "the closed, undrained session was not counted as awaiting drain ($3, want $((AWAIT0+1)))"
ok "T5d closing does not free the slot: it moves from live to awaiting_drain until a poller sees it"
for i in $(seq 1 12); do
  sess poll "$SID2" 1s >/dev/null 2>&1
  AFT=$(capnums "$(./bin/tendril sessions -config "$D/client.json" -capacity)"); set -- $AFT
  [ "$2" = "$INUSE0" ] && break
  sleep 1
done
[ "$2" = "$INUSE0" ] || viol "the slot never came back after the close was polled (in_use=$2, want $INUSE0)"
[ "$3" = "$AWAIT0" ] || viol "awaiting_drain stayed elevated after the drain ($3, want $AWAIT0)"
[ "$4" = "$((CAP-$2))" ] || viol "available stopped tracking capacity-in_use after the drain ($4)"
ok "T5e after a poller observes the close the slot is released and the arithmetic holds again"

# --- T6: the relay table ceiling, and the remedy the docs promise ------------
# The misreading T5 exposes becomes an actual refusal here. Filling the table is
# done with sessions that are **closed but never polled**: each one keeps its
# slot, so the live list stays short while the table reaches its bound. Then the
# remedy - a poller draining one closed entry - is shown to admit new work long
# before the idle bound.
capjson(){ ./bin/tendril sessions -config "$D/client.json" -capacity; }
cfield(){ capnums "$1" | cut -d' ' -f"$2"; }
CAPN=$(cfield "$(capjson)" 1); INUSE0=$(cfield "$(capjson)" 2); AWAIT0=$(cfield "$(capjson)" 3); IDLEN=$(cfield "$(capjson)" 5)
NEED=$((CAPN-INUSE0))
[ "$NEED" -ge 1 ] || fail "T6 setup: the relay table already holds $INUSE0/$CAPN at baseline - this rehearsal needs free slots to be meaningful"
FILLLIST=""; opened=0
for i in $(seq 1 "$NEED"); do
  read -r ost osid < <(sess open "$DEVID" lab operator 80 24)
  [ "$ost" = "201" ] && [ -n "$osid" ] && [ "$osid" != "None" ] || fail "T6 fill stopped at $opened/$NEED opens: $ost $osid"
  opened=$((opened+1)); FILLLIST="$FILLLIST $osid"
  read -r cst _ < <(sess act "$osid" close)
  [ "$cst" = "200" ] || fail "T6 close of fill session $i refused: $cst"
done
[ "$opened" = "$NEED" ] || viol "T6 filled $opened slots but the table has $NEED free ones - the fill loop is not doing what it claims"
wait_draining "$((AWAIT0+opened))"
FULLJ=$(capjson); FI=$(cfield "$FULLJ" 2); FA=$(cfield "$FULLJ" 3); FV=$(cfield "$FULLJ" 4)
[ "$FI" = "$CAPN" ] || viol "after filling, in_use=$FI want $CAPN"
[ "$FA" = "$((AWAIT0+opened))" ] || viol "after filling, awaiting_drain=$FA want $((AWAIT0+opened)) - closed sessions were not all counted as draining"
[ "$FV" = "0" ] || viol "after filling, available=$FV want 0"
LIVEN=$(sess list | tail -c +4 | python3 -c "import json,sys; print(len(json.load(sys.stdin)))")
[ "$LIVEN" -le $((CAPN/8)) ] || viol "the live session list showed $LIVEN entries while the table held $CAPN - the very misreading this rehearsal exists to expose"
ok "T6a $opened sessions opened and closed with no early refusal, and $LIVEN entries are visible live while $FI/$CAPN slots are held ($FA awaiting a poller's drain)"
read -r st9 body9 < <(sess open "$DEVID" lab operator 80 24)
[ "$st9" = "429" ] || viol "session $((opened+1)) was admitted ($st9) instead of refused at the $CAPN-slot ceiling - the boundary is not where the docs say it is"
printf '%s\n' "$body9" | grep -q "RESOURCE_LIMIT: broker session table full" || viol "ceiling refusal missing the exact reason token: $body9"
printf '%s\n' "$body9" | grep -qF "($CAPN/$CAPN held" || viol "refusal does not carry the held count ($CAPN/$CAPN held): $body9"
printf '%s\n' "$body9" | grep -qF "awaiting a poller's drain" || viol "refusal does not explain the draining entries: $body9"
printf '%s\n' "$body9" | grep -qF "$((IDLEN/60)) minutes idle" || viol "refusal does not state the idle bound: $body9"
ok "T6b the refusal names the reason and the accounting in the same sentence: $body9"
DRAINED=""
for sid in $FILLLIST; do
  for k in $(seq 1 6); do
    sess poll "$sid" 1s >/dev/null 2>&1
    [ "$(cfield "$(capjson)" 2)" = "$((CAPN-1))" ] && { DRAINED=$sid; break 2; }
    sleep 0.5
  done
done
[ -n "$DRAINED" ] || viol "no poller drained a closed entry: in_use stayed at $CAPN, so the free remedy the operator docs promise does not work"
read -r st10 sid10 < <(sess open "$DEVID" lab operator 80 24)
[ "$st10" = "201" ] && [ -n "$sid10" ] && [ "$sid10" != "None" ] || viol "a drained slot did not admit a new session: $st10 $sid10"
ok "T6c one poller draining one closed entry freed a slot and the next open was admitted - the idle bound is not the only way back"
sess act "$sid10" close >/dev/null 2>&1
# Drain this window's own completed sessions before testing unrelated cases.
for sid in $FILLLIST $sid10; do
  for _ in $(seq 1 20); do
    R=$(sess poll "$sid" 200ms)
    STATE=$(printf '%s' "$R" | lab_observe session-state) || fail 'invalid fill-session observation'
    [ "$STATE" = closed ] && break
  done
  [ "$STATE" = closed ] || fail 'fill-session did not close'
done

# --- T2: capability admission before any PTY work ----------------------------
read -r ST BODY < <(sess open "$DEV2" lab2 operator 80 24)
[ "$ST" = "403" ] || fail "T2 terminal open on a terminal-less device: want 403, got $ST $BODY"
printf '%s\n' "$BODY" | grep -q "PERMISSION_DENIED" || fail "T2 refusal missing PERMISSION_DENIED: $BODY"
ok "T2 files.read-only device refused with exact PERMISSION_DENIED (no PTY work done)"

# --- T3: offline refusal ------------------------------------------------------
kill -9 "$EPPID" 2>/dev/null || true; wait "$EPPID" 2>/dev/null || true
lab_wait_device "$D/client.json" "$DEVID" lab offline || fail "T3 endpoint not observed offline"
read -r ST BODY < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "409" ] || fail "T3 session on offline device: want 409, got $ST $BODY"
printf '%s\n' "$BODY" | grep -q "DEVICE_OFFLINE" || fail "T3 refusal missing DEVICE_OFFLINE: $BODY"
printf '%s\n' "$BODY" | grep -qiE "live ready stream" || fail "T3 refusal did not state that sessions need a live stream: $BODY"
ok "T3 offline device refused: DEVICE_OFFLINE + explicit 'live ready stream'"

# --- T4: sessions are not durable across a device reconnect ------------------
lab_start ep3 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
wait_online term-lab || fail "terminal endpoint never came back"
read -r ST SID2 < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] || fail "T4 reopen after reconnect refused: $ST $SID2"
sleep 1
kill -9 "$EPPID" 2>/dev/null || true; wait "$EPPID" 2>/dev/null || true
SEEN=no
for i in $(seq 1 10); do
  R=$(sess poll "$SID2" 2s)
  STATE=$(printf '%s' "$R" | lab_observe session-state) || fail "T4 poll did not provide a valid session state"
  if [ "$STATE" = closed ]; then SEEN=yes; break; fi
  sleep 0.5
done
[ "$SEEN" = yes ] || fail "T4 poller never observed the session ending when the device stream died"
read -r ST BODY < <(sess act "$SID2" input 'echo late')
[ "$ST" = "404" ] || [ "$ST" = "409" ] || fail "T4 input after the stream died: want 404/409, got $ST $BODY"
printf '%s\n' "$BODY" | grep -qE "SESSION_CLOSED|SESSION_LOST" || fail "T4 refusal after loss missing machine token: $BODY"
ok "T4 device death ends the session: poller sees the close, late input refused with SESSION_CLOSED/SESSION_LOST"
lab_start ep4 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
wait_online term-lab || fail "terminal endpoint never came back the second time"
read -r ST BODY < <(sess poll "$SID2" 1s)
[ "$ST" = "404" ] || fail "T4 the old session id RESUMED after reconnect (want 404 SESSION_CLOSED, got $ST $BODY)"
printf '%s\n' "$BODY" | grep -q "SESSION_CLOSED" || fail "T4 resume refusal missing SESSION_CLOSED: $BODY"
LIST=$(sess list) || fail "T4 session list request failed"
printf '%s' "$LIST" | lab_observe session-absent "$SID2" || fail "T4 session absence not observed"
ok "T4 after reconnect the same session id is NOT resumable (404 SESSION_CLOSED): replay covers records, not terminals"

# --- T7: a slow poller loses output, never the command -----------------------
read -r ST SID3 < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] || fail "T7 could not open a session for the shed window: $ST $SID3"
# One burst that outruns the 256-frame queue while nobody is polling it.
# Large enough that the burst cannot plausibly be absorbed by the 256-frame
# queue: ~1 MB through the PTY, so discards are certain while nobody polls.
sess act "$SID3" input 'awk "BEGIN{for(i=1;i<=200000;i++)print \"L\" i}"; echo BURSTDONE'$'\r' >/dev/null
sleep 3
# Read the operator view BEFORE anything is polled: at this instant the queue
# should be exactly full and the discards already counted.
read -r LST LFULL < <(sess listfull)
LDROP=$(printf '%s' "$LFULL" | python3 -c "
import json,sys
sid='$SID3'
for x in json.load(sys.stdin):
    if x.get('session_id')==sid:
        print(int(x.get('dropped_output') or 0)); break
else:
    print(-1)")
OUTST=$(printf '%s' "$LFULL" | python3 -c "
import json,sys
sid='$SID3'
for x in json.load(sys.stdin):
    if x.get('session_id')==sid:
        print(int(x.get('outstanding_output_frames') or 0)); break
else:
    print(-1)")
[ "$LDROP" -ge 0 ] 2>/dev/null || fail "T7 the bursting session vanished from the live list before its counters could be read"
[ "$LDROP" -gt 0 ] 2>/dev/null || fail "T7 the burst produced no shed at all (dropped_output=$LDROP) - the fixture is not outrunning the queue, so this window proves nothing"
[ "$OUTST" = "256" ] 2>/dev/null || viol "T7 the queue was $OUTST frames while discards were being counted, not the 256 the operator guidance states"
CLIJSON=$(./bin/tendril sessions -config "$D/client.json" 2>/dev/null)
CDROP=$(printf '%s' "$CLIJSON" | python3 -c "
import json,sys
sid='$SID3'
for x in json.load(sys.stdin):
    if x.get('session_id')==sid:
        print(int(x.get('dropped_output') or 0)); break
else:
    print(-1)")
[ "$CDROP" = "$LDROP" ] 2>/dev/null || viol "T7 the CLI and the API disagree about the shed count: CLI=$CDROP API=$LDROP"
# The poll reply must carry the same number, not a different accounting.
PDROP=0
for i in $(seq 1 6); do
  R=$(sess poll "$SID3" 2s)
  PDROP=$(printf '%s\n' "$R" | python3 -c 'import json,sys; print(json.loads(sys.stdin.read().split(" ",1)[1]).get("dropped",0))' 2>/dev/null || echo 0)
  [ "$PDROP" -ge "$LDROP" ] 2>/dev/null && break
done
[ "$PDROP" = "$LDROP" ] 2>/dev/null || viol "T7 the poll reply reports a different shed count than the live list: poll=$PDROP list=$LDROP"
# Shedding output must never shed execution: a fresh command still runs.
sess act "$SID3" input 'echo AFTER-$((3*7))'$'\r' >/dev/null
SEEN=no
for i in $(seq 1 25); do
  R=$(sess poll "$SID3" 2s)
  printf '%s\n' "$R" | grep -q 'AFTER-21' && { SEEN=yes; break; }
done
[ "$SEEN" = yes ] || fail "T7 after a shed the next command never delivered its output - shedding was allowed to affect execution"
sess act "$SID3" close >/dev/null
for i in $(seq 1 10); do
  R=$(sess poll "$SID3" 1s)
  printf '%s\n' "$R" | grep -qE '"closed": true|"closed":true' && break
done
ok "T7 a slow poller sheds output only: $LDROP frames discarded and visible identically in the poll reply, the live list (dropped_output=$LDROP) and the CLI, queue held at $OUTST/256, and the next command still executed"
# --- T8: the operator close ends a session it does not own -------------------
# OPERATIONS promises `tendril session-close -id <id>` ends someone else's
# session "exactly as if the owning client had detached". That is a claim about
# the CLI verb, not the API, so the verb itself is what gets rehearsed.
read -r ST SID4 < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] || fail "T8 could not open a session for the operator-close window: $ST $SID4"
sleep 1
KIDS_OPEN=0
for i in $(seq 1 40); do
  KIDS_OPEN=$(pgrep -P "$EPPID" 2>/dev/null | wc -l | tr -d ' ')
  [ "${KIDS_OPEN:-0}" -ge 1 ] && break
  sleep 0.25
done
[ "${KIDS_OPEN:-0}" -ge 1 ] || fail "T8 self-check: no PTY child under the endpoint within 10s of attaching - the no-orphan assertion below would be vacuous"
read -r CST CAP0 < <(sess capacity)
IN0=$(capget "$CAP0" in_use)
AW0=$(capget "$CAP0" awaiting_drain)
CLOSED_OUT=$(./bin/tendril session-close -config "$D/client.json" -id "$SID4" 2>&1)
CST=$?
[ "$CST" = "0" ] || fail "T8 operator close via the CLI verb failed (exit $CST): $CLOSED_OUT"
printf '%s\n' "$CLOSED_OUT" | grep -q "$SID4" || viol "T8 the session-close verb did not report the session it closed: $CLOSED_OUT"
wait_draining "$((AW0+1))"
read -r CST CAP1 < <(sess capacity)
IN1=$(capget "$CAP1" in_use)
AW1=$(capget "$CAP1" awaiting_drain)
# The baseline was sampled with this session already open, so an operator close
# must leave the count where it is: the entry is held until a poller drains it.
[ "$IN1" = "$IN0" ] 2>/dev/null || viol "T8 the operator close changed the held-slot count with no poller (in_use $IN0 -> $IN1)"
[ "$AW1" = "$((AW0+1))" ] 2>/dev/null || viol "T8 the operator close did not move the entry into awaiting_drain (awaiting $AW0 -> $AW1)"
sess list | grep -q "\"$SID4\"" && viol "T8 an operator-closed session is still shown as live"
ENDSEEN=no
for i in $(seq 1 10); do
  R=$(sess poll "$SID4" 2s)
  printf '%s\n' "$R" | grep -qE '"closed": ?true' && { ENDSEEN=yes; break; }
done
[ "$ENDSEEN" = yes ] || fail "T8 the owning client never learned that an operator closed its session"
ORPH=no
for i in $(seq 1 20); do
  KIDS=$(pgrep -P "$EPPID" 2>/dev/null | wc -l | tr -d ' ')
  [ "${KIDS:-0}" = "0" ] && { ORPH=yes; break; }
  sleep 0.5
done
[ "$ORPH" = yes ] || viol "T8 ORPHAN PTY child survived an operator close (endpoint still has $(pgrep -P "$EPPID" 2>/dev/null | wc -l | tr -d ' ') children)"
read -r CST CAP2 < <(sess capacity)
IN2=$(capget "$CAP2" in_use)
read -r CST CAP3 < <(sess capacity)
AW3=$(capget "$CAP3" awaiting_drain)
[ "$IN2" = "$((IN0-1))" ] 2>/dev/null || viol "T8 the slot was not released after the close was observed (in_use $IN2, baseline $IN0)"
[ "$AW3" = "$AW0" ] 2>/dev/null || viol "T8 the drain did not return awaiting_drain to its baseline (awaiting $AW0 -> $AW1 during, $AW3 after)"
read -r ST BODY < <(sess act "$SID4" close)
[ "$ST" = "404" ] || fail "T8 a second close of the same session: want 404, got $ST $BODY"
printf '%s\n' "$BODY" | grep -q "SESSION_CLOSED" || fail "T8 repeat close missing SESSION_CLOSED: $BODY"
# The REST refusal is not what an operator or a script sees: the CLI is. The
# broker can be correct at its own layer and the verb can still flatten the
# message - this session found exactly that twice in other layers - so the
# process output and the exit status are asserted, not assumed.
CLIERR=$(./bin/tendril session-close -config "$D/client.json" -id "$SID4" 2>&1 >/dev/null)
CLIrc=$?
[ "$CLIrc" -ne 0 ] || viol "T8 a repeat close of a drained session exited 0 from the CLI - the verb is no longer reporting the broker's refusal"
printf '%s' "$CLIERR" | grep -q "SESSION_CLOSED" || fail "T8 the CLI hid the refusal token from whoever called it: $CLIERR"
printf '%s' "$CLIERR" | grep -q "404" || fail "T8 the CLI dropped the status code an operator would branch on: $CLIERR"
ok "T8 operator close ends a foreign session: CLI verb exits 0, slot moves to awaiting_drain and frees only on a poller's drain, the owning client is told, and no orphan child remains"



# --- T9: the idle reap, on a bound the rehearsal can actually reach ----------
# The bound is 30 minutes in production and no CI window can wait that long, so
# the broker restarts with session_idle_seconds set - the same setting an
# operator edits in host.json. Earlier windows keep the production default;
# shortening it globally would reap their sessions mid-drill.
kill "$HOSTPID" 2>/dev/null
for i in $(seq 1 20); do kill -0 "$HOSTPID" 2>/dev/null || break; sleep 0.25; done
python3 - "$D/host/host.json" <<'PY'
import json, sys
p = sys.argv[1]
cfg = json.load(open(p))
cfg["session_idle_seconds"] = 5
json.dump(cfg, open(p, "w"))
PY
grep -q session_idle_seconds "$D/host/host.json" || fail "T9 the idle bound was not written to host.json - the window below would test nothing"
lab_start hostb ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "T9 broker never came back up with the rehearsal bound"
wait_online term-lab || fail "T9 the terminal endpoint never came back after the restart"
read -r CST CAPC < <(sess capacity)
BOUND=$(capget "$CAPC" idle_timeout_seconds)
[ "$BOUND" = "5" ] || viol "T9 the broker came up with idle_timeout_seconds=$BOUND, not the rehearsal bound of 5 - the setting is not reaching the capacity read"
read -r B0 _ < <(printf '%s %s' "$(capget "$CAPC" in_use)" "$(capget "$CAPC" awaiting_drain)")
K0=$(pgrep -P "$EPPID" 2>/dev/null | wc -l | tr -d ' ')
read -r ST SIDR < <(sess open "$DEVID" lab operator 80 24)
[ "$ST" = "201" ] || fail "T9 could not open the session to be reaped: $ST $SIDR"
sess act "$SIDR" input 'sleep 600 & echo REAP-PID-$!'$'\r' >/dev/null
REAPPID=""
for i in $(seq 1 25); do
  R=$(sess poll "$SIDR" 2s)
  REAPPID=$(printf '%s\n' "$R" | python3 -c "
import json,sys,re
b=json.loads(sys.stdin.read().split(' ',1)[1])
for f in b.get('frames',[]):
    m=re.search(r'REAP-PID-(\\d+)', f.get('data') or '')
    if m: print(m.group(1)); break
else: print('')")
  [ -n "$REAPPID" ] && break
done
[ -n "$REAPPID" ] || fail "T9 never saw the background pid - the orphan assertion below would be vacuous"
kill -0 "$REAPPID" 2>/dev/null || fail "T9 fixture: the background command is not running"
K1=$(pgrep -P "$EPPID" 2>/dev/null | wc -l | tr -d ' ')
[ "$K1" -gt "$K0" ] || fail "T9 self-check: the shell did not add a process under the endpoint while attached"
read -r CST CAPO < <(sess capacity)
INU_O=$(capget "$CAPO" in_use)
[ "$INU_O" = "$((B0+1))" ] 2>/dev/null || viol "T9 the session to be reaped is not holding its slot (in_use $INU_O, baseline $B0)"
# The periodic worker must close the idle PTY without another session open.
SHELL_PIDS=$(lab_observe children "$EPPID") || fail 'idle shell inspection failed'
[ -n "$SHELL_PIDS" ] || fail 'idle fixture had no shell'
sleep 6
for pid in $SHELL_PIDS $REAPPID; do
  gone=no
  for _ in $(seq 1 20); do
    state=$(lab_observe process "$pid") || fail 'idle process inspection failed'
    [ "$state" = absent ] && { gone=yes; break; }
    sleep 0.1
  done
  [ "$gone" = yes ] || viol "T9 recorded shell/background PID $pid survived idle cleanup"
done
R=$(sess poll "$SIDR" 200ms)
STATE=$(printf '%s' "$R" | lab_observe session-state) || fail 'idle completion was invalid'
[ "$STATE" = closed ] || fail 'idle termination was not confirmed to the poller'
printf '%s' "$R" | grep -q SESSION_IDLE_TIMEOUT || fail 'idle close reason was lost'
grep -q "idle bound is 5 seconds" "$D/hostb.log" || fail 'configured bound was not logged'
read -r CST CAPEND < <(sess capacity)
[ "$(capget "$CAPEND" in_use)" = "$B0" ] || fail 'drained idle session retained a slot'
ok 'T9 periodic idle cleanup ended the recorded shell and background job; late poll retained its reason'

# --- T10: an attach learns *why* its device died ----------------------------
# #162 made the client carry the broker's close reason and the CLI name it on
# stderr. Nothing else in this drill drives `tendril terminal`, so without this
# window the fix stays unit-pinned and the operator's actual experience - a
# terminal that simply goes quiet because the device vanished - is unrehearsed.
# The verb opens its own session: `terminal` takes -device/-route, not an id,
# which is the honest shape for this window - an operator attaching gets a
# session the CLI made, and only the CLI can tell them how it ended.
wait_online term-lab || fail "T10 the terminal device is not online"
: > "$D/att.out"; : > "$D/att.err"
mkfifo "$D/attach.in"
exec 3<>"$D/attach.in"
./bin/tendril terminal -config "$D/client.json" -device "$DEVID" -route lab -profile operator -cols 80 -rows 24 < "$D/attach.in" > "$D/att.out" 2> "$D/att.err" &
ATTPID=$!
LAB_PIDS+=("$ATTPID")
printf 'echo ATTACHED-ONCE\r' >&3
SEEN=no
for i in $(seq 1 24); do
  grep -q "ATTACHED-ONCE" "$D/att.out" && { SEEN=yes; break; }
  kill -0 "$ATTPID" 2>/dev/null || break
  sleep 0.5
done
[ "$SEEN" = yes ] || fail "T10 the attach never produced output, so its death would be unobservable anyway: $(head -c 200 "$D/att.err")"
kill -9 "$EPPID" 2>/dev/null; wait "$EPPID" 2>/dev/null
# Nobody sends an attach a goodbye: it has to notice through the poll loop.
GONE=no
for i in $(seq 1 40); do
  kill -0 "$ATTPID" 2>/dev/null || { GONE=yes; break; }
  sleep 0.5
done
[ "$GONE" = yes ] || { kill "$ATTPID" 2>/dev/null; fail "T10 the attach never noticed its device dying (still attached after 20s)"; }
# Either honest path may carry the token: the broker's synthesized end frame, or
# the CLI's own note when a poller's page carried no such frame (that path is
# pinned by cmd/tendril/session_end_test.go, which no external rehearsal can
# reach). What this window pins is the operator-visible outcome: a device that
# vanished never leaves an attach guessing.
grep -qE "SESSION_LOST: device stream ended" "$D/att.err" \
  || fail "T10 the attach exited without naming why it ended: $(head -c 240 "$D/att.err")"
grep -q "ATTACHED-ONCE" "$D/att.out" || viol "T10 the transcript lost bytes the attach had already received (stdout must stay byte-clean, not restart)"
exec 3>&-
lab_start ep5 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
ok "T10 an attach on a dead device stream says so: transcript kept, exit noticed by the poller alone, and the loss named on stderr"

echo "TERMINAL-SESSIONS-DRILL: PTY geometry, ordered output, close/idle process cleanup, capacity, backpressure and non-durable CLI loss reporting verified"
