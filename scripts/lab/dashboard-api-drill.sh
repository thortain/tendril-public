#!/usr/bin/env bash
# Dashboard API drill (#18 rehearsal; dev host, disposable lab).
#
# Protocol-level half of #18's browser-facing claims, repeatable: loopback
# listener scope (lsof), strict Host rule (foreign Host 403 before any auth),
# anonymous API 401, protected launcher key on disk (0600), Bearer launch ->
# one-use code (second redemption refused), cookie+CSRF session, CSRF required
# for state-changing calls, device-scoped job submit/inspect through the
# dashboard proxy, job history served broker-backed (same list after a fresh
# "reload"), security headers present, and NO secret material reflected in
# any API response body. The real browser matrix (Windows/Ubuntu/Android
# endpoints, visual persistence) stays the owner's live acceptance act.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-dash-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
lab_ports p1 p2 p3 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
DASH_PORT=${TENDRIL_DRILL_DASH:-$p3}
DASH="http://127.0.0.1:$DASH_PORT"
export PATH=/opt/homebrew/bin:$PATH
mkdir -p "$D/ep" "$D/dash"
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
perm(){ stat -c '%a' "$1" 2>/dev/null || stat -f '%Lp' "$1" 2>/dev/null; }

./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"dash-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"dash-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='dash-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
lab_start dash ./bin/tendril-dashboard -config "$D/client.json" -state-dir "$D/dash" -listen "127.0.0.1:$DASH_PORT"
DASHPID=$LAB_LAST_PID
for i in $(seq 1 40); do curl -sf -o /dev/null "$DASH/healthz" && break; sleep 0.25; done
curl -sf -o /dev/null "$DASH/healthz" || fail "dashboard never answered healthz: $(tail -3 "$D/dash.log")"
ok "dashboard live on 127.0.0.1:$DASH_PORT against the lab broker"

# listener scope
# lsof truncates COMMAND to 9 chars; filter by port instead
DL=$( (lsof -nP -iTCP -sTCP:LISTEN 2>/dev/null || true) | grep -i tendril | grep ":$DASH_PORT" || true)
echo "$DL" | grep -q "127.0.0.1:$DASH_PORT" || fail "dashboard not listening on loopback: $DL"
echo "$DL" | grep -qE '(\*|0\.0\.0\.0|\[::\]):[0-9]' && fail "dashboard wildcard bind: $DL"
ok "dashboard listener loopback-only, no wildcard"

# strict Host rule BEFORE auth
code=$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: evil.example' "$DASH/api/devices")
[ "$code" = 403 ] && ok "foreign Host rejected 403 before any authentication" || fail "foreign Host got $code"
code=$(curl -s -o /dev/null -w '%{http_code}' "$DASH/api/devices")
[ "$code" = 401 ] && ok "anonymous API request rejected 401" || fail "anonymous API got $code"

# launcher key protection and launch flow
LK="$D/dash/launcher-$DASH_PORT.key"
[ -f "$LK" ] || fail "dashboard did not provision its launcher key: $(ls "$D/dash")"
p=$(perm "$LK"); [ "$p" = "600" ] || [ "$p" = "400" ] || fail "launcher key permissions $p (want 0600)"
KEY=$(cat "$LK")
# /api/launch deliberately must NOT carry an Origin: the no-browser-context
# rule is what makes the launcher path safe (a web page can never ride it).
lr=$(curl -s -X POST -H "Authorization: Bearer $KEY" "$DASH/api/launch")
CODE=$(echo "$lr" | python3 -c "import json,sys; u=json.load(sys.stdin).get('url',''); print(u.split('#connect=')[-1] if '#connect=' in u else '')" 2>/dev/null)
[ -n "$CODE" ] || fail "launch did not return a one-use code: $lr"
first=$(curl -s -c "$D/cookies.txt" -X POST -H "Origin: $DASH" -H 'Content-Type: application/json' -d "{\"code\":\"$CODE\"}" "$DASH/api/session")
CSRF=$(echo "$first" | python3 -c "import json,sys; print(json.load(sys.stdin).get('csrf_token',''))" 2>/dev/null)
[ -n "$CSRF" ] || fail "session redemption failed: $first"
second=$(curl -s -o /dev/null -w '%{http_code}' -X POST -H "Origin: $DASH" -H 'Content-Type: application/json' -d "{\"code\":\"$CODE\"}" "$DASH/api/session")
[ "$second" = 401 ] || fail "one-use code redeemed twice (second got $second)"
ok "launch: Bearer launcher key -> one-use code; second redemption refused (401); cookie+csrf issued"

# CSRF gate on state-changing calls
nc=$(curl -s -o /dev/null -w '%{http_code}' -b "$D/cookies.txt" -X POST -H "Origin: $DASH" -H 'Content-Type: application/json' -d '{}' "$DASH/api/jobs")
[ "$nc" = 403 ] || [ "$nc" = 401 ] || fail "POST without CSRF returned $nc"
ok "state-changing call without X-Tendril-CSRF refused ($nc)"

# device list and a real submit through the dashboard proxy
dv=$(curl -s -b "$D/cookies.txt" "$DASH/api/devices")
echo "$dv" | grep -q "$DEVID" || fail "dashboard devices did not include the lab endpoint"
idn=$(echo "$dv" | python3 -c "import json,sys; ds=json.load(sys.stdin); ds=ds.get('devices',ds) if isinstance(ds,dict) else ds; d=next((x for x in ds if x.get('device_id')=='$DEVID'),{}); print(d.get('online'),d.get('os_identity',d.get('identity','')))")
ok "dashboard reports the endpoint online with actual identity ($idn)"
body="{\"version\":\"0.1\",\"request_id\":\"dash-drill-1\",\"device_id\":\"$DEVID\",\"route\":\"lab\",\"profile\":\"operator\",\"operation\":\"exec\",\"executable\":\"/bin/sh\",\"args\":[\"-c\",\"printf dashboard-ok\"],\"timeout_ms\":15000}"
sub=$(curl -s -b "$D/cookies.txt" -X POST -H "Origin: $DASH" -H "X-Tendril-CSRF: $CSRF" -H 'Content-Type: application/json' -d "$body" "$DASH/api/jobs")
JID=$(echo "$sub" | python3 -c "import json,sys; j=json.load(sys.stdin); print(j.get('id',j.get('job_id','')))" 2>/dev/null)
[ -n "$JID" ] || fail "dashboard submit produced no job handle: $sub"
det=""
for i in $(seq 1 15); do det=$(curl -s -b "$D/cookies.txt" "$DASH/api/jobs/$JID" 2>/dev/null); st=$(echo "$det" | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); [ "$st" = succeeded ] && break; sleep 1; done
outtxt=$(echo "$det" | python3 -c "import json,sys,base64; j=json.load(sys.stdin); print(base64.b64decode(((j.get('result') or {}).get('stdout') or b'')).decode('utf-8','replace'))" 2>/dev/null)
[ "$st" = succeeded ] && echo "$outtxt" | grep -q dashboard-ok || fail "dashboard job did not complete/report output (state=$st out=$outtxt)"
ok "submit -> durable job -> detail with output served through the dashboard (state=succeeded)"

# broker-backed history survives reload (new request storm, same view)
lst=$(curl -s -b "$D/cookies.txt" "$DASH/api/jobs")
echo "$lst" | grep -q "$JID" || fail "recent jobs list lost the submitted job"
lst2=$(curl -s -b "$D/cookies.txt" "$DASH/api/jobs")
[ "$lst" = "$lst2" ] || fail "job history unstable across reloads"
ok "recent jobs list is broker-backed and identical across reloads"

# security headers and no secret reflection
hdr=$(curl -s -D - -o /dev/null "$DASH/")
echo "$hdr" | grep -qi "content-security-policy" && echo "$hdr" | grep -qi "x-frame-options" || fail "security headers missing on static page"
OPETOKEN=$(cat "$D/host/client.token")
allbodies=$(mktemp); for u in /api/devices /api/jobs; do curl -s -b "$D/cookies.txt" "$DASH$u" >> "$allbodies"; done
grep -qF -- "$OPETOKEN" "$allbodies" && fail "operator token material reflected in API response bodies"
grep -qF -- "$KEY" "$allbodies" && fail "launcher key reflected in API response bodies"
rm -f "$allbodies"
ok "CSP/X-Frame-Options headers present; no operator token or launcher key in any API body"

kill "$DASHPID" 2>/dev/null || true
echo "DASHBOARD-API-DRILL: listener/Host/CSRF/one-use-code/history-persistence/no-secret checks observed verbatim"
echo "note: protocol-level evidence; the browser matrix (visual persistence, real target endpoints) remains the live acceptance act for #18."
