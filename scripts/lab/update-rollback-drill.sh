#!/usr/bin/env bash
# Interrupted-update recovery drill (#13 UPDATE-01 rehearsal; dev host only).
#
# A candidate that PASSES every gate (signature, hash, version probe) and
# gets applied, but then never comes back when actually started: the
# "candidate never starts or reconnects" case from the acceptance line.
# Asserted, verbatim, at the shared-core level:
#   probe-passing-but-broken candidate (reports the version when probed,
#   exits immediately when run for real) is accepted by swap and applied;
#   the endpoint goes OFFLINE after restart on the bad binary (no re-
#   registration, honest offline view - not a fake online);
#   recovery restores the PRIOR version via the same swap core pointed at
#   the retained backup - never relying on the candidate process - and the
#   SAME device id re-registers reporting the ORIGINAL announced version;
#   job history and the spawn ledger are unchanged across the whole
#   apply-go-bad-recover cycle (recovery never re-executes anything).
# Honest limits printed at the end: the scoped helpers automate the
# restart-and-watch loop (Windows tasks / systemd units / Termux); this
# drills the manual-operator shape of exactly that loop against the same
# primitives those helpers use.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-updaterollback-drill || exit 1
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
endpoint_online(){ ./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); d=next((x for x in ds if x.get('name')=='upd-rb'),{}); print((d.get('online') and d.get('version')) or 'offline')"; }

go build -trimpath -o "$D/bin/tendril-endpoint" ./cmd/tendril-endpoint || fail "build old endpoint"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"upd-rb","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"upd-rb","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep "$D/bin/tendril-endpoint" -config "$D/ep/endpoint.json"
EPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='upd-rb' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
VER0=$(endpoint_online); [ "$VER0" != "offline" ] || fail "no announced version"
cat > "$D/rq.pre.json" <<EOF
{"request_id":"pre1","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo r >> $W/spawnlog.pre; exit 0"],"timeout_ms":5000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.pre.json" -wait 10s > "$D/j.pre.json" 2>/dev/null
PREID=$(python3 -c "import json; print(json.load(open('$D/j.pre.json')).get('job_id',''))" 2>/dev/null)
n0=$(grep -c r "$W/spawnlog.pre" 2>/dev/null || echo 0)
[ -n "$PREID" ] && [ "$n0" = 1 ] || fail "pre-update job did not run exactly once"
ok "baseline: online announcing $VER0, one job executed (ledger 1)"

# BAD candidate: reports version on probe (passes every gate), dies when run for real
cat > "$D/serve/tendril-endpoint-$OSNAME-$ARCH" <<'EOF'
#!/bin/sh
if [ "$1" = "-version" ]; then echo 9.9.7-deadend; exit 0; fi
exit 1
EOF
chmod +x "$D/serve/tendril-endpoint-$OSNAME-$ARCH"
./bin/tendril update keygen -key "$D/sign.key" -out "$D/pub.key" >/dev/null || fail keygen
SHA=$(lab_sha256 "$D/serve/tendril-endpoint-$OSNAME-$ARCH")
SIZE=$(wc -c < "$D/serve/tendril-endpoint-$OSNAME-$ARCH" | tr -d ' ')
cat > "$D/manifest.json" <<EOF
{"version":"9.9.7-deadend","built":"$BUILT","expires":"$EXPIRES","artifacts":[{"os":"$OSNAME","arch":"$ARCH","file":"tendril-endpoint-$OSNAME-$ARCH","sha256":"$SHA","size":$SIZE}]}
EOF
./bin/tendril update sign -file "$D/manifest.json" -key "$D/sign.key" -out "$D/env.json" >/dev/null || fail sign
SRVPORT=${TENDRIL_DRILL_HTTP:-$p3}
lab_start srv python3 -m http.server "$SRVPORT" --bind 127.0.0.1 --directory "$D/serve"
for i in $(seq 1 10); do curl -sf -o /dev/null "http://127.0.0.1:$SRVPORT/tendril-endpoint-$OSNAME-$ARCH" && break; sleep 1; done
./bin/tendril update fetch -envelope "$D/env.json" -pubkey "$D/pub.key" -base-url http://127.0.0.1:$SRVPORT -out "$D/bin/staged" >/dev/null || fail fetch
./bin/tendril update verify-binary -envelope "$D/env.json" -pubkey "$D/pub.key" -out "$D/bin/staged" >/dev/null || fail verify
./bin/tendril update swap -binary "$D/bin/tendril-endpoint" -staged "$D/bin/staged" -expect-version 9.9.7-deadend >/dev/null 2>&1 || fail "gated swap refused a candidate that passes every gate (it should be applied, then fail live)"
ok "probe-passing-but-dead candidate passed all gates and was applied (gates cannot see run-time death - that is what recovery is for)"

kill -9 "$EPID" 2>/dev/null || true; wait "$EPID" 2>/dev/null || true; sleep 0.5
lab_start epN "$D/bin/tendril-endpoint" -config "$D/ep/endpoint.json"
EPID=$LAB_LAST_PID
gone=""; for i in $(seq 1 15); do st=$(endpoint_online); [ "$st" = "offline" ] && { sleep 3; st=$(endpoint_online); }; [ "$st" = "offline" ] && gone=1 && break; sleep 1; done
[ "$gone" = 1 ] || fail "endpoint never went offline on the dead candidate (honest offline view missing)"
ok "device view honestly reports OFFLINE on the dead candidate - no registration, no fake online"

# recovery: swap the retained backup back through the same core, never touching the candidate process
BK=$(ls "$D/bin" | grep tendril-backup | head -1)
[ -n "$BK" ] || fail "no retained backup to recover from"
# The swap core refuses to stage INTO its own backup slot (it would clobber
# the retained backup mid-move); an operator recovering a backup copies it
# to a fresh name first - which is exactly what this does.
cp "$D/bin/$BK" "$D/bin/recovery-candidate"
rec=$(./bin/tendril update swap -binary "$D/bin/tendril-endpoint" -staged "$D/bin/recovery-candidate" -expect-version "$VER0" 2>&1) || fail "recovery swap refused: $rec"
kill -9 "$EPID" 2>/dev/null || true; wait "$EPID" 2>/dev/null || true; sleep 0.5
lab_start epN "$D/bin/tendril-endpoint" -config "$D/ep/endpoint.json"
EPID=$LAB_LAST_PID
VER2=""; for i in $(seq 1 30); do VER2=$(endpoint_online); [ "$VER2" != "offline" ] && break; sleep 1; done
[ "$VER2" = "$VER0" ] || fail "after recovery endpoint reports '$VER2' (want original $VER0)"
DEVID2=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='upd-rb' and x.get('online')),''))")
[ "$DEVID2" = "$DEVID" ] || fail "recovery changed the device id ($DEVID -> $DEVID2)"
ok "recovered to the prior version via the same swap core + backup; SAME device id online announcing $VER0 again"

J1=$(./bin/tendril job -config "$D/client.json" -id "$PREID" -wait 3s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null)
[ "$J1" = succeeded ] || fail "pre-update job degraded across the bad-update cycle (state=$J1)"
n1=$(grep -c r "$W/spawnlog.pre" 2>/dev/null || echo 0)
[ "$n1" = 1 ] || fail "recovery re-executed prior work (ledger $n1)"
ok "job history and ledger unchanged through apply-go-bad-recover: recovery never re-executes"


echo "UPDATE-ROLLBACK-DRILL: gated-but-dead candidate, honest offline view, and backup-based recovery to the prior version observed end-to-end"
echo "limits: this is the manual-operator shape of the loop; the scoped helpers (Windows tasks, systemd units, Termux) automate exactly this restart-and-watch recovery on pilot hosts, which remains the live acceptance act for #13."
