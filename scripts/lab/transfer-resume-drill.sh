#!/usr/bin/env bash
# Transfer resume drill (#9 resumable transfers, #14 broker-state durability).
# The transfer contract says the request_id is the resume handle and the
# staged offset is authoritative. This rehearses it against a live endpoint:
#   U1 kill the upload CLI mid-stream: the transfer stays staged with a
#      strictly partial offset, and the destination file is NOT visible;
#   U2 the broker is then KILLED and restarted: the transfer must survive as
#      staged with a persisted offset that never runs AHEAD of what was
#      acknowledged (the code flushes acknowledged offsets to SQLite lazily,
#      so a hard kill legitimately rolls back to the last persisted value -
#      the endpoint's part-file idempotency covers that replayed window);
#   U3 re-running the CLI with the SAME request_id resumes from the durable
#      offset and completes; the landed file hashes equal to the source;
#   D1 a download interrupted mid-stream leaves a guarded partial: a NEW
#      request_id refuses with the explicit partial-exists message, while the
#      same request_id resumes to a byte-exact file.
# Timing windows are labelled and retried; invented offsets, visible partials and
# hash mismatches are FATAL invariants, not retryable.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-transfer-resume-drill || exit 1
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
mkdir -p "$D/ep" "$D/f"
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }
ok(){ echo "ok: $1"; }
api_up(){ for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }

tstat(){ # prints "state offset" for request_id $1 via the authenticated API
  python3 - "$D" "$1" "$API_PORT" <<'PY'
import json,ssl,sys,urllib.request
d,rid,port=sys.argv[1],sys.argv[2],sys.argv[3]
c=json.load(open(d+'/client.json'))
tok=open(c['token_file']).read().strip(); api='127.0.0.1:%s'%port
ctx=ssl.create_default_context(cafile=d+'/host/ca.pem')
req=urllib.request.Request('https://%s/v1/transfers'%api, headers={'Authorization':'Bearer '+tok,'Host':'tendril.test'})
try:
    with urllib.request.urlopen(req,context=ctx,timeout=5) as r:
        ts=json.load(r).get('transfers',[])
except Exception as e:
    print('ERR',e); sys.exit(0)
for t in ts:
    if t.get('request_id')==rid:
        print(t.get('state',''), t.get('offset',-1)); break
else:
    print('missing',0)
PY
}

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api never up"
printf '{"name":"tr-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"tr-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='tr-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
ok "lab online: $DEVID"

SRC="$D/f/src.bin"; SIZE=$((16*1024*1024)); FLOOR=$((8*1024*1024))
# The partial window has a floor as well as a ceiling. On a GitHub runner the whole
# 16 MiB upload completed before the first wall-clock kill elapsed (measured:
# state=succeeded offset=16777216 of 16777216 at the 1.0s attempt), so the kill is
# now triggered by the transfer record - but killing at the first partial sample
# (measured: 196608 of 96 MiB) leaves the broker's own record at offset 0, because
# the broker persists transfer records on its own events and restart recovery merges
# whatever was last persisted. U2's claim is about that record, so the window opens
# only once at least half the file has streamed: partial for the client, durable
# enough for the record the drill then reads.
python3 -c "import os,sys; open(sys.argv[1],'wb').write(os.urandom(int(sys.argv[2])))" "$SRC" "$SIZE"
SSHA=$(lab_sha256 "$SRC")
REMOTE="$D/f/landed.bin"

# --- U1: interrupt an upload mid-stream -------------------------------------
entered=no; OFF=0; KDELAY=watched
# The kill is triggered by the transfer record showing a strictly partial offset,
# not by a guessed delay: the runner is faster than any fixed sleep assumption.
watch_up(){ python3 - "$D" "$1" "$API_PORT" "$SIZE" "$FLOOR" <<'PY'
import json,ssl,sys,time,urllib.request
d,rid,port,size,floor=sys.argv[1],sys.argv[2],sys.argv[3],int(sys.argv[4]),int(sys.argv[5])
tok=open(json.load(open(d+'/client.json'))['token_file']).read().strip()
api='127.0.0.1:%s'%port
ctx=ssl.create_default_context(cafile=d+'/host/ca.pem')
for _ in range(2000):
    req=urllib.request.Request('https://%s/v1/transfers'%api, headers={'Authorization':'Bearer '+tok,'Host':'tendril.test'})
    try:
        ts=json.load(urllib.request.urlopen(req,context=ctx,timeout=3)).get('transfers',[])
    except Exception:
        time.sleep(0.04); continue
    t=next((x for x in ts if x.get('request_id')==rid), None)
    if t:
        st=t.get('state'); off=int(t.get('offset') or 0)
        if st=='staged' and floor <= off < size: sys.exit(0)
        if st in ('succeeded','failed'): sys.exit(2)
    time.sleep(0.04)
sys.exit(1)
PY
}
for attempt in 1 2 3; do
  UPLOAD_RID="res$attempt"
  lab_start up ./bin/tendril upload -config "$D/client.json" -request-id "$UPLOAD_RID" -device "$DEVID" -route lab -profile operator -local "$SRC" -remote "$REMOTE" -mode create > "$D/up1.out" 2>"$D/up1.err"
  UPID=$LAB_LAST_PID
  WRC=0; watch_up "$UPLOAD_RID" || WRC=$?
  kill -9 "$UPID" 2>/dev/null || true; wait "$UPID" 2>/dev/null || true
  read -r ST OFF < <(tstat "$UPLOAD_RID")
  if [ "$ST" = "staged" ] && [ "$OFF" -gt 0 ] && [ "$OFF" -lt "$SIZE" ]; then entered=yes; break; fi
  [ "$WRC" = 2 ] && echo "note: attempt $attempt completed before any in-window sample (state=$ST offset=$OFF of $SIZE)"
  # window not entered: clean the partial (abort) and retry
  if [ "$ST" = "staged" ]; then
    python3 - "$D" "$UPLOAD_RID" "$API_PORT" <<'PY'
import json,ssl,sys,urllib.request
d,rid,port=sys.argv[1],sys.argv[2],sys.argv[3]
tok=open(json.load(open(d+'/client.json'))['token_file']).read().strip()
api='127.0.0.1:%s'%port
ctx=ssl.create_default_context(cafile=d+'/host/ca.pem')
req=urllib.request.Request('https://%s/v1/transfers'%api, headers={'Authorization':'Bearer '+tok,'Host':'tendril.test'})
ts=json.load(urllib.request.urlopen(req,context=ctx,timeout=5)).get('transfers',[])
tid=next((t['transfer_id'] for t in ts if t.get('request_id')==rid),'')
if tid:
    req2=urllib.request.Request('https://%s/v1/transfers/%s/abort'%(api,tid),data=b'{}',method='POST',headers={'Authorization':'Bearer '+tok,'Host':'tendril.test','Content-Type':'application/json'})
    urllib.request.urlopen(req2,context=ctx,timeout=5)
PY
  fi
  rm -f "$REMOTE"
done
[ "$entered" = yes ] || { read -r ST OFF < <(tstat "$UPLOAD_RID"); fail "U1 never entered the partial window (state=$ST offset=$OFF of $SIZE) after 3 attempts"; }
ok "U1 upload killed on the first in-window sample -> staged with partial offset $OFF/$SIZE; destination check next"
[ ! -e "$REMOTE" ] || viol "U1 partial upload VISIBLE at the destination path"

# --- U2: broker restart retains transfer and durable cursor -----------------
kill -9 "$HOSTPID" 2>/dev/null || true; wait "$HOSTPID" 2>/dev/null || true
sleep 0.5
lab_start host2 ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api not back after broker restart"
read -r ST2 OFF2 < <(tstat "$UPLOAD_RID")
[ "$ST2" = "staged" ] || viol "transfer state lost across broker restart (was staged@${OFF}, now $ST2)"
[ "$OFF2" -ge 0 ] || viol "negative persisted staged offset $OFF2"
# The documented contract (broker.go transferOffsets comment): acknowledged
# offsets are flushed to SQLite LAZILY, so a hard kill rolls the visible
# offset back to the last persisted value and the endpoint's part-file
# idempotency covers the replayed window. The observable API OVERLAYS the
# live in-memory offset before the kill, so OFF is the live value and OFF2
# the persisted one (possibly zero before the first 4 MiB flush). The invariant that matters: the persisted offset never
# runs AHEAD of what was acknowledged (ahead = invented bytes, unprovable
# resume) and the transfer is never lost. Byte-exactness of the replayed
# window is proven in U3, not asserted here.
[ "$OFF2" -le "$OFF" ] || viol "persisted offset ran AHEAD of the last observed live offset (${OFF} -> ${OFF2}): bytes invented"
REPLAY=$((OFF-OFF2))
# Re-opening a staged transfer requires the device connection (same offline
# rule as job submit), so wait for the endpoint to re-register after the
# broker restart before resuming.
ONL=""
for i in $(seq 1 30); do ONL=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((str(bool(x.get('online'))) for x in ds if x.get('name')=='tr-lab'),''))"); [ "$ONL" = "True" ] && break; sleep 1; done
[ "$ONL" = "True" ] || fail "endpoint never re-registered after the broker restart"
ok "U2 transfer survived the broker kill; persisted offset $OFF2 <= live $OFF (replay window ${REPLAY} bytes covered by endpoint idempotency)"

# --- U3: same request_id resumes and lands byte-exact -----------------------
./bin/tendril upload -config "$D/client.json" -request-id "$UPLOAD_RID" -device "$DEVID" -route lab -profile operator -local "$SRC" -remote "$REMOTE" -mode create > "$D/up2.out" 2>"$D/up2.err" || fail "resume upload failed: $(head -1 "$D/up2.err")"
grep -q '"state": *"succeeded"' "$D/up2.out" || fail "resume did not report succeeded: $(head -c 200 "$D/up2.out")"
[ -e "$REMOTE" ] || fail "resumed upload did not land the file"
LSHA=$(lab_sha256 "$REMOTE"); [ "$LSHA" = "$SSHA" ] || viol "resumed upload hash mismatch ($LSHA vs $SSHA) - resumed stream corrupted"
ok "U3 same request_id resumed from the persisted offset and landed byte-exact despite the ${REPLAY}-byte replay window (endpoint idempotency proven, not asserted)"

# --- D1: interrupted download: resume handle + rename-only-on-success -------
DL="$D/f/dl.bin"; PARTF="$DL.tendril-part"
dent=no
for attempt in 1 2 3; do
  DOWNLOAD_RID="dl$attempt"
  rm -f "$DL" "$PARTF"
  lab_start dn ./bin/tendril download -config "$D/client.json" -request-id "$DOWNLOAD_RID" -device "$DEVID" -route lab -profile operator -local "$DL" -remote "$REMOTE" > "$D/dn1.out" 2>"$D/dn1.err"
  DNID=$LAB_LAST_PID
  deadline=$((SECONDS+90))
  while [ "$SECONDS" -lt "$deadline" ]; do
    PB=$(wc -c < "$PARTF" 2>/dev/null || echo 0)
    [ "$PB" -ge "$FLOOR" ] && [ "$PB" -lt "$SIZE" ] && break
    kill -0 "$DNID" 2>/dev/null || break
    sleep 0.04
  done
  kill -9 "$DNID" 2>/dev/null || true; wait "$DNID" 2>/dev/null || true
  read -r DST DOFF < <(tstat "$DOWNLOAD_RID")
  if [ -e "$PARTF" ] && [ "$DST" = "staged" ] && [ "$DOFF" -gt 0 ] && [ "$DOFF" -lt "$SIZE" ]; then dent=yes; break; fi
  # window missed (finished too fast): abort the transfer and retry
  python3 - "$D" "$DOWNLOAD_RID" "$API_PORT" <<'PY'
import json,ssl,sys,urllib.request
d,rid,port=sys.argv[1],sys.argv[2],sys.argv[3]
tok=open(json.load(open(d+'/client.json'))['token_file']).read().strip()
api='127.0.0.1:%s'%port
ctx=ssl.create_default_context(cafile=d+'/host/ca.pem')
req=urllib.request.Request('https://%s/v1/transfers'%api, headers={'Authorization':'Bearer '+tok,'Host':'tendril.test'})
ts=json.load(urllib.request.urlopen(req,context=ctx,timeout=5)).get('transfers',[])
tid=next((t['transfer_id'] for t in ts if t.get('request_id')==rid and t.get('state')=='staged'),'')
if tid:
    req2=urllib.request.Request('https://%s/v1/transfers/%s/abort'%(api,tid),data=b'{}',method='POST',headers={'Authorization':'Bearer '+tok,'Host':'tendril.test','Content-Type':'application/json'})
    urllib.request.urlopen(req2,context=ctx,timeout=5)
PY
done
[ "$dent" = yes ] || { read -r DST DOFF < <(tstat "$DOWNLOAD_RID"); fail "D1 never entered the partial window (state=$DST offset=$DOFF part=$([ -e "$PARTF" ] && echo yes || echo no)) after 3 attempts"; }
[ ! -e "$DL" ] || viol "D1 partial download VISIBLE at the final path before completion"
ok "D1 download killed on the first in-window sample of the staged part file: partial bytes staged, final path still absent (rename happens only on success)"
# The resume handle is the request id: with NO request id the CLI must refuse
# rather than silently start a second transfer over staged bytes.
FAIL=$(./bin/tendril download -config "$D/client.json" -device "$DEVID" -route lab -profile operator -local "$DL" -remote "$REMOTE" 2>&1); rc=$?
[ "$rc" -ne 0 ] || fail "D1 a request-id-less download silently resumed over a partial"
printf '%s\n' "$FAIL" | grep -qiE "partial download exists" || fail "D1 resume-handle guard missing: $FAIL"
ok "D1 no request id -> explicit partial-exists refusal (the request id is the resume handle)"
./bin/tendril download -config "$D/client.json" -request-id "$DOWNLOAD_RID" -device "$DEVID" -route lab -profile operator -local "$DL" -remote "$REMOTE" > "$D/dn2.out" 2>"$D/dn2.err" || fail "D1 same-id download resume failed: $(head -1 "$D/dn2.err")"
DSHA=$(lab_sha256 "$DL"); [ "$DSHA" = "$SSHA" ] || viol "resumed download hash mismatch"
[ ! -e "$PARTF" ] || viol "D1 resumed download left the part file in place after success"
ok "D1 same request_id resumed the partial and landed byte-exact; part file renamed away"

echo "TRANSFER-RESUME-DRILL: partial staging invisible, transfer survives broker restart with permitted cursor rollback, same-request resume byte-exact both directions"
