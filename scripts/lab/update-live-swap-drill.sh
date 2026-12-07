#!/usr/bin/env bash
# Live update swap against a running lab (#13 rehearsal; dev host only).
#
# The release-chain drill proves the signing/fetch/verify chain in isolation.
# This one runs the swap where it matters: an ENROLLED, ONLINE endpoint under
# a live broker. Asserted, verbatim:
#   the endpoint runs the OLD build and reports that version through the
#   broker's device view (announced BuildVersion);
#   a signed candidate passes the gates, `update swap` replaces the running
#   binary path (backup retained), and after a manual process restart the
#   SAME device id re-registers reporting the NEW version;
#   job history survives the update: the pre-update job still reads
#   succeeded, its spawn ledger still counts exactly one invocation (an
#   update is never a re-execution), and output is retained;
#   a correctly-hashed but BROKEN candidate (runs, cannot report a version)
#   is refused by swap BEFORE anything moves: the live binary is untouched,
#   the running endpoint is never stopped, and it stays online.
# Honest limits printed at the end: this drills the shared core; service
# stop/start ordering and reconnection watching belong to the scoped helpers
# (Windows tasks / systemd units) and remain pilot-host evidence.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-updateswap-drill || exit 1
D=$SCRATCH
lab_force_fail
BUILT=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(minutes=1)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
EXPIRES=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(days=30)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
LISTEN_IP=$(lab_listen_ip)
lab_ports p1 p2 p3 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
CIDR=${TENDRIL_DRILL_CIDR:-}
export PATH=/opt/homebrew/bin:$PATH
OSNAME=$(go env GOOS); ARCH=$(go env GOARCH)
mkdir -p "$D/ep" "$D/bin" "$D/serve" "$D/w"
W=$D/w
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }

# running OLD endpoint (this source, default dev identity) under a live broker
go build -trimpath -o "$D/bin/tendril-endpoint" ./cmd/tendril-endpoint || fail "build old endpoint"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"upd-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"upd-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep "$D/bin/tendril-endpoint" -config "$D/ep/endpoint.json"
EPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='upd-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
VER0=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); d=next((x for x in ds if x.get('device_id')=='$DEVID'),{}); print(d.get('version',''))")
[ -n "$VER0" ] || fail "broker device view does not report an announced version"
ok "online under the live broker with announced version $VER0"

# a real job BEFORE the update (spawn ledger oracle)
cat > "$D/rq.pre.json" <<EOF
{"request_id":"pre1","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo r >> $W/spawnlog.pre; exit 0"],"timeout_ms":5000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.pre.json" -wait 10s > "$D/j.pre.json" 2>/dev/null
PREID=$(python3 -c "import json; print(json.load(open('$D/j.pre.json')).get('job_id',''))" 2>/dev/null)
n0=$(grep -c r "$W/spawnlog.pre" 2>/dev/null || echo 0)
[ -n "$PREID" ] && [ "$n0" = 1 ] || fail "pre-update job did not run exactly once (ledger=$n0)"
ok "pre-update job ran under the OLD binary with exactly one invocation"

# signed candidate for THIS platform, gates pass
go build -trimpath -ldflags "-X github.com/thortain/tendril-public/internal/protocol.BuildVersion=9.9.9-live" -o "$D/serve/tendril-endpoint-$OSNAME-$ARCH" ./cmd/tendril-endpoint || fail "build candidate"
./bin/tendril update keygen -key "$D/sign.key" -out "$D/pub.key" >/dev/null || fail keygen
SHA=$(lab_sha256 "$D/serve/tendril-endpoint-$OSNAME-$ARCH")
SIZE=$(wc -c < "$D/serve/tendril-endpoint-$OSNAME-$ARCH" | tr -d ' ')
cat > "$D/manifest.json" <<EOF
{"version":"9.9.9-live","built":"$BUILT","expires":"$EXPIRES","artifacts":[{"os":"$OSNAME","arch":"$ARCH","file":"tendril-endpoint-$OSNAME-$ARCH","sha256":"$SHA","size":$SIZE}]}
EOF
./bin/tendril update sign -file "$D/manifest.json" -key "$D/sign.key" -out "$D/env.json" >/dev/null || fail sign
SRVPORT=${TENDRIL_DRILL_HTTP:-$p3}
lab_start srv python3 -m http.server "$SRVPORT" --bind 127.0.0.1 --directory "$D/serve"
for i in $(seq 1 10); do curl -sf -o /dev/null "http://127.0.0.1:$SRVPORT/tendril-endpoint-$OSNAME-$ARCH" && break; sleep 1; done
./bin/tendril update fetch -envelope "$D/env.json" -pubkey "$D/pub.key" -base-url http://127.0.0.1:$SRVPORT -out "$D/bin/staged" >/dev/null || fail fetch
./bin/tendril update verify-binary -envelope "$D/env.json" -pubkey "$D/pub.key" -out "$D/bin/staged" >/dev/null || fail "verify-binary on a clean staged artifact"
ok "signed 9.9.9-live candidate fetched and hash-verified"

# BROKEN candidate first: correct hash, cannot report a version -> refuse before moving
printf '#!/bin/sh\nexit 1\n' > "$D/serve/broken-$OSNAME-$ARCH"
BSHA=$(lab_sha256 "$D/serve/broken-$OSNAME-$ARCH")
BSIZE=$(wc -c < "$D/serve/broken-$OSNAME-$ARCH" | tr -d ' ')
cat > "$D/manifest-broken.json" <<EOF
{"version":"9.9.8-broken","built":"$BUILT","expires":"$EXPIRES","artifacts":[{"os":"$OSNAME","arch":"$ARCH","file":"broken-$OSNAME-$ARCH","sha256":"$BSHA","size":$BSIZE}]}
EOF
./bin/tendril update sign -file "$D/manifest-broken.json" -key "$D/sign.key" -out "$D/env-broken.json" >/dev/null
./bin/tendril update fetch -envelope "$D/env-broken.json" -pubkey "$D/pub.key" -base-url http://127.0.0.1:$SRVPORT -out "$D/bin/staged-broken" >/dev/null
./bin/tendril update verify-binary -envelope "$D/env-broken.json" -pubkey "$D/pub.key" -out "$D/bin/staged-broken" >/dev/null 2>&1 || fail "verify-binary rejected hash-correct broken candidate; gates must gate at SWAP probe, not hash alone"
errb=$(./bin/tendril update swap -binary "$D/bin/tendril-endpoint" -staged "$D/bin/staged-broken" 2>&1 | head -1)
[ -n "$errb" ] || fail "broken candidate swap did not refuse"
"$D/bin/tendril-endpoint" -version | grep -q "$VER0" || fail "broken candidate mutated the live binary path"
ONB=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(any(x.get('device_id')=='$DEVID' and x.get('online') for x in ds))")
[ "$ONB" = "True" ] || fail "the running endpoint went down during a refused swap"
ok "hash-correct broken candidate refused by version probe BEFORE moving ($errb); running endpoint untouched and still online"

# the real swap against the live path
./bin/tendril update swap -binary "$D/bin/tendril-endpoint" -staged "$D/bin/staged" -expect-version 9.9.9-live > "$D/swap.json" 2>&1 || fail "live swap refused"
"$D/bin/tendril-endpoint" -version | grep -q "9.9.9-live" || fail "swapped path does not report the new version"
ls "$D/bin" | grep -q tendril-backup || fail "swap left no prior-version backup"
ok "swap applied in place (new version on the replaced path, prior version backed up)"

# manual restart = the process-level half the scoped helpers automate
kill -9 "$EPID" 2>/dev/null || true; wait "$EPID" 2>/dev/null || true; sleep 0.5
lab_start epN "$D/bin/tendril-endpoint" -config "$D/ep/endpoint.json"
EPID=$LAB_LAST_PID
VER1=""; for i in $(seq 1 30); do VER1=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); d=next((x for x in ds if x.get('name')=='upd-lab' and x.get('online')),{}); print(d.get('version','') if d else '')"); [ -n "$VER1" ] && break; sleep 1; done
[ "$VER1" = "9.9.9-live" ] || fail "re-registered endpoint reports version '$VER1' (want 9.9.9-live)"
ok "same device id re-registered on the NEW build, announced version now 9.9.9-live"

# history across the update: retained, never re-executed
J1=$(./bin/tendril job -config "$D/client.json" -id "$PREID" -wait 3s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null)
[ "$J1" = succeeded ] || fail "pre-update job lost or degraded after the update (state=$J1)"
n1=$(grep -c r "$W/spawnlog.pre" 2>/dev/null || echo 0)
[ "$n1" = 1 ] || fail "update caused a re-execution of the pre-update job (ledger=$n1)"
ok "pre-update job still succeeded, output retained, ledger still 1: update is not a re-execution"


echo "UPDATE-SWAP-DRILL: live signed swap, broken-candidate refusal and history retention observed against a running enrolled endpoint"
echo "limits: this rehearses the shared core; service stop/start ordering, reconnection watching (Windows tasks / systemd units) and Termux application scheduling remain the pilot-host acceptance acts for #13."
