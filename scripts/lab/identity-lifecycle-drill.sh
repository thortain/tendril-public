#!/usr/bin/env bash
# Identity-lifecycle drill (#14 rehearsal; dev host, disposable lab only).
#
# Stages (each prints ok/DRILL-FAIL and the run exits non-zero on any failure):
#   1  baseline: enrolled endpoint runs an exec job.
#   2  RESTORE-01 half: backup the live broker WHILE a job is in flight; stop
#      it; restore into a fresh state dir; start the restored broker; the same
#      endpoint refuses the new authority until an explicit transition,
#      then reconnects with its device identity unchanged. Jobs reconcile WITHOUT a
#      second invocation (command-side spawn ledger is the oracle), and the
#      pre-crash in-flight job never executes twice.
#   3  active revocation: revoke while CONNECTED: the live stream is closed
#      immediately (devices go offline); the revoked endpoint cannot
#      reconnect even with an otherwise-valid certificate; a command still
#      running on the endpoint is reconciled by the broker, not silently lost.
#   4  explicit re-enrollment under the SAME logical device id: online again,
#      exec works again.
# Honest limits printed at the end: certificate EXPIRY cannot be lab-drilled
# (leaf validity is fixed at three months, renewal window 30 days; expired
# identity must re-enroll because renewal streams over mTLS that no longer
# authenticates — code-level only here), and the two-restored-brokers-on-one-
# endpoint conflict is only implied by per-connection stream epochs, not
# exercised with two live brokers by this script.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-identity-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
export PATH=/opt/homebrew/bin:$PATH
W=$D/w
mkdir -p "$D" "$W" "$D/ep"
[ -e "$D/client.json" ] && { echo "scratch $D not empty; remove it or set TENDRIL_DRILL_DIR"; exit 1; }
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }

# readiness probe uses the tendril CLI, not curl: the broker's Ed25519 leaf
# is not negotiable by every system TLS stack (macOS curl fails the handshake
# with "peer doesn't support any of the certificate's signature algorithms"),
# while the CLI is the reference client.
start_host(){ lab_start "host.$2" ./bin/tendril-host -config "$1"; HP=$LAB_LAST_PID; for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && return 0; sleep 0.25; done; fail "host ($2) never became ready"; }
start_ep(){ lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; echo "$LAB_LAST_PID" > "$D/ep.pid"; }
devjson(){ ./bin/tendril devices -config "$D/client.json" 2>/dev/null; }
dev_field(){ devjson | python3 -c "import json,sys; ds=json.load(sys.stdin); d=next((x for x in ds if x.get('name')=='id-lab'),None); print((d or {}).get('$1',''))"; }
jobid(){ for i in $(seq 1 30); do id=$(python3 -c "import json; print(json.load(open('$D/j.$1.json')).get('job_id',''))" 2>/dev/null); [ -n "$id" ] && { echo "$id"; return; }; sleep 0.2; done; }
job_get(){ jid=$(jobid "$1"); [ -n "$jid" ] && ./bin/tendril job -config "$D/client.json" -id "$jid" -wait "${2:-1s}" 2>/dev/null; }
submitjob(){ cat > "$D/req.$1.json" <<EOF
{"request_id":"$1","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo r >> $W/spawnlog.$1; sleep $2; touch $W/exited.$1"],"timeout_ms":60000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/req.$1.json" -wait 100ms >"$D/j.$1.json" 2>"$D/j.$1.err" & }
spawns(){ [ -f "$W/spawnlog.$1" ] && grep -c r "$W/spawnlog.$1" || echo 0; }

# --- setup lab --------------------------------------------------------------
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
start_host "$D/host/host.json" orig
printf '{"name":"id-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"id-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
start_ep
DEVID=""
for i in $(seq 1 30); do DEVID=$(dev_field device_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never came online"
ok "enrolled: $DEVID online"

# --- 1 baseline -------------------------------------------------------------
submitjob base 1
st=""; for i in $(seq 1 15); do st=$(job_get base 1s | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); [ "$st" = succeeded ] && break; sleep 1; done
[ "$st" = succeeded ] && [ "$(spawns base)" = 1 ] || fail "baseline job state=$st spawns=$(spawns base)"
ok "stage 1: baseline exec succeeded, one invocation"

# --- 2 backup + restore -----------------------------------------------------
submitjob inflight 6
sleep 1
./bin/tendril-host backup -config "$D/host/host.json" -out "$D/snap.tar.gz" >/dev/null 2>&1 || fail "backup verb"
[ -s "$D/snap.tar.gz" ] || fail "snapshot missing"
kill "$HP" 2>/dev/null || true; wait "$HP" 2>/dev/null || true; sleep 0.5
./bin/tendril-host restore -in "$D/snap.tar.gz" -state "$D/host2" >/dev/null 2>&1 || fail "restore verb"
start_host "$D/host2/host.json" restored
python3 - "$D" <<'PY' || fail 'restored installation did not receive a new broker identity'
import json,sys
d=sys.argv[1]
a=json.load(open(d+'/host/host.json'))['broker_id']
b=json.load(open(d+'/host2/host.json'))['broker_id']
assert a and b and a!=b
PY
fenced=no
for i in $(seq 1 60); do
  if grep -q BROKER_IDENTITY_MISMATCH "$D/ep.log"; then fenced=yes; break; fi
  sleep 0.25
done
[ "$fenced" = yes ] || fail 'new restored authority was not refused'
lab_wait_device "$D/client.json" "$DEVID" lab offline || fail 'refused authority did not report exact route offline'
# This disposable operator deliberately selects the new authority. The
# endpoint restart may make its previous in-flight outcome unknown; never
# call that automatic continuation or resubmit it with a new request ID.
kill -9 "$(cat "$D/ep.pid")" 2>/dev/null || true
wait "$(cat "$D/ep.pid")" 2>/dev/null || true
python3 - "$D/ep/endpoint.json" <<'PY'
import json,sys
p=sys.argv[1]; c=json.load(open(p)); c['allow_broker_change']=True
with open(p,'w') as f: json.dump(c,f)
PY
start_ep
st=""; for i in $(seq 1 30); do [ "$(dev_field online)" = "True" ] && break; sleep 1; done
[ "$(dev_field online)" = "True" ] || fail "endpoint did not reconnect to restored broker"
kill "$(cat "$D/ep.pid")" 2>/dev/null || true
wait "$(cat "$D/ep.pid")" 2>/dev/null || true
python3 - "$D" <<'PY' || fail 'selected authority was not persisted'
import json,sys
d=sys.argv[1]; p=d+'/ep/endpoint.json'; c=json.load(open(p))
assert open(d+'/ep/state/broker-id').read().strip()==json.load(open(d+'/host2/host.json'))['broker_id']
c['allow_broker_change']=False
with open(p,'w') as f: json.dump(c,f)
PY
start_ep
lab_wait_device "$D/client.json" "$DEVID" lab online || fail 'persisted authority failed after override removal'
NID=$(dev_field device_id); [ "$NID" = "$DEVID" ] || fail "identity changed after restore: $NID != $DEVID"
st=""; for i in $(seq 1 20); do st=$(job_get inflight 1s | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); case "$st" in outcome_unknown|succeeded|failed|cancelled) break;; esac; sleep 1; done
n=$(spawns inflight)
case "$st" in outcome_unknown|succeeded) : ;; *) fail "in-flight job after restore: $st";; esac
[ "$n" = 1 ] || fail "in-flight job invoked $n times across restore (want exactly 1)"
ok "stage 2: fresh authority refused, explicitly selected and rebound with override removed; same device id; prior job state=$st with exactly one invocation"

# --- 3 revocation while connected -------------------------------------------
# N2: "offline" must be an OBSERVED False from a reachable view, never the
# empty value a downed CLI or missing device row produces - otherwise the
# revocation assertions pass against nothing. honest_online yields True,
# False, or ANOMALY (which can only fail).
honest_online(){ local v; v=$(dev_field online); case "$v" in True|False) printf '%s' "$v";; *) printf 'ANOMALY';; esac; }
[ "$(honest_online)" = "True" ] || fail "device was not provably online before revoke - the offline assertions below would be vacuous"
submitjob during 8
sleep 1
printf '{"device_id":"%s","route":"lab"}' "$DEVID" > "$D/revoke.json"
./bin/tendril revoke -config "$D/client.json" -file "$D/revoke.json" >/dev/null 2>&1 || fail "revoke verb"
online="True"; for i in $(seq 1 10); do online=$(honest_online); [ "$online" = "False" ] && break; sleep 0.5; done
[ "$online" = "False" ] && ok "revoke while connected: stream closed immediately, device honestly offline within ${i}x0.5s" || fail "device view did not transition to an observed offline (last=$online)"
sleep 2
# endpoint tries to reconnect with its still-valid certificate: must be refused
online2=$(honest_online)
[ "$online2" = "False" ] && ok "revoked endpoint refused reconnection although its certificate is otherwise valid" || fail "revoked endpoint reconnection not honestly refused (view=$online2)"
st=""; for i in $(seq 1 20); do st=$(job_get during 1s | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); case "$st" in outcome_unknown|succeeded|failed|cancelled) break;; esac; sleep 1; done
case "$st" in outcome_unknown|succeeded|cancelled) ok "in-flight job under revocation reconciled to $st (not silently lost)";; *) fail "revocation job state=$st";; esac

# --- 4 explicit re-enrollment under the same logical id ----------------------
python3 - "$D" "$DEVID" <<'PY'
import json,sys
d,devid=sys.argv[1],sys.argv[2]
json.dump({"name":"id-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"],"device_id":devid},open(d+'/spec2.json','w'))
PY
./bin/tendril enroll -config "$D/client.json" -file "$D/spec2.json" -out "$D/ticket2.json" >/dev/null || fail "re-enrollment ticket for existing device"
# The endpoint removes the consumed enrollment token AND drops the token_file
# reference from its config after enrolling once - a re-enrollment must
# therefore re-stage the token and re-attach the reference, deliberately.
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket2.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
cfgp=os.path.join(d,'ep','endpoint.json'); cfg=json.load(open(cfgp))
cfg['token_file']=os.path.join(d,'ep','token.txt')
json.dump(cfg,open(cfgp,'w'))
PY
rm -f "$D/ep/cert.pem" "$D/ep/key.pem" "$D/ep/enrollment.csr"   # a stale CSR from the consumed identity must go too
kill -9 "$(cat "$D/ep.pid")" 2>/dev/null || true; sleep 0.5
start_ep
online3=""; for i in $(seq 1 30); do online3=$(dev_field online); NID2=$(dev_field device_id); [ "$online3" = "True" ] && break; sleep 1; done
[ "$online3" = "True" ] || fail "re-enrolled endpoint never came back"
[ "$NID2" = "$DEVID" ] && ok "re-enrolled under the SAME logical device id: $DEVID" || fail "re-enrollment changed identity: $NID2"
submitjob after 1
st=""; for i in $(seq 1 15); do st=$(job_get after 1s | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); [ "$st" = succeeded ] && break; sleep 1; done
[ "$st" = succeeded ] && ok "stage 4: exec works again after re-enrollment" || fail "post-re-enrollment job state=$st"

echo "---- limits (stated, not glossed) ----"
echo "certificate EXPIRY: not lab-drillable (leaf validity fixed at 3 months, renewal window 30 days); renewal requires a live authenticated stream, so an expired identity can only re-enroll - code-level evidence only (renew.go)."
echo "two restored brokers against one endpoint: per-connection stream epochs fence stale streams (visible in ep.log), but this script did not run two live brokers against one endpoint."
echo "IDENTITY-LIFECYCLE-DRILL: restore, revocation and re-enrollment observed as above"
