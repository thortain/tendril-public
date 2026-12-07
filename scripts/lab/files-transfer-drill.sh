#!/usr/bin/env bash
# File-adapter and transfer contract drill (#5 adapters, #9 conflict-aware
# writes and resumable transfers - the conflict guarantees had only unit-test
# coverage, never a live-endpoint rehearsal).
#
# Truthful classes (per the code, not inventions):
#   * protocol-level rejections happen at SUBMIT time (400): malformed
#     expected_sha256, expected_sha256 outside replace mode;
#   * endpoint-level conflicts surface as a FAILED job whose preserved error
#     carries the exact token (FILE_CONFLICT ..., UNSUPPORTED_WRITE_MODE,
#     ABSOLUTE_PATH_REQUIRED, and the raw OS error for create-over-existing -
#     native errors stay native);
#   * successful paths compare SHA256, never eyeballed text.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-files-drill || exit 1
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

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"files-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"files-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='files-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
ok "lab online: $DEVID"

# request helper: builds JSON with python (bytes stay exact), submits WITHOUT
# -wait so submit-side 400s are visible as non-zero exit with the message.
sub(){ python3 -c "
import json,sys
req={'request_id':sys.argv[1],'device_id':sys.argv[2],'route':'lab','profile':'operator','operation':sys.argv[3],'path':sys.argv[4]}
if len(sys.argv)>5 and sys.argv[5]: req['content']=sys.argv[5]
if len(sys.argv)>6 and sys.argv[6]: req['write_mode']=sys.argv[6]
if len(sys.argv)>7 and sys.argv[7]: req['expected_sha256']=sys.argv[7]
print(json.dumps(req))" "$1" "$DEVID" "$2" "$3" "$4" "$5" "$6" > "$D/req.$1.json"; }
jobstate(){ ./bin/tendril job -config "$D/client.json" -id "$1" -wait 3s 2>/dev/null; }
jerr(){ jobstate "$1" | python3 -c "import json,sys; print((json.load(sys.stdin).get('result') or {}).get('error',''))"; }
jsha(){ jobstate "$1" | python3 -c "import json,sys; print((json.load(sys.stdin).get('result') or {}).get('sha256',''))"; }
jid(){ python3 -c "import json; print(json.load(open('$D/j.$1.json')).get('job_id',''))" 2>/dev/null; }
# submit expecting a FAILED job carrying an exact error token
rejects_job(){ local label=$1 want=$2 rid=$1
  ./bin/tendril submit -config "$D/client.json" -file "$D/req.$rid.json" -wait 100ms > "$D/j.$rid.json" 2>"$D/j.$rid.err"
  id=$(jid "$rid"); [ -n "$id" ] || fail "$label: no job id: $(head -1 "$D/j.$1.err")"
  st=""; for i in $(seq 1 20); do st=$(jobstate "$id" | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null); [ "$st" = failed ] && break; sleep 0.5; done
  [ "$st" = failed ] || fail "$label: state=$st (want failed)"
  e=$(jerr "$id"); printf '%s\n' "$e" | grep -qF -- "$want" || fail "$label: error='$e' want token '$want'"
  ok "$label: job failed with preserved token: $e"; }
# submit expecting a 400 at SUBMIT time (protocol validation, never a job)
rejects_submit(){ local label=$1 want=$2 rid=$1
  out=$(./bin/tendril submit -config "$D/client.json" -file "$D/req.$rid.json" -wait 100ms 2>&1); rc=$?
  [ "$rc" -ne 0 ] || fail "$label: submit accepted a malformed request: $out"
  printf '%s\n' "$out" | lab_observe cli-error 400 "$want" || fail "$label: output '$out' want token '$want'"
  ok "$label: refused at submit time: $(printf '%s\n' "$out" | head -1)"; }

BIN="$D/f/blob.bin"
python3 -c "import sys,os; open(sys.argv[1],'wb').write(bytes([0,1,2,253,254,255])+os.urandom(4096)+bytes([10,13,0,9]))" "$BIN"
B64=$(python3 -c "import base64,sys; print(base64.b64encode(open(sys.argv[1],'rb').read()).decode())" "$BIN")
BSHA=$(lab_sha256 "$BIN")

# --- create + read: exact bytes, encoding raw-bytes -------------------------
sub f1 files.write "$D/f/a.bin" "$B64" create ""
./bin/tendril submit -config "$D/client.json" -file "$D/req.f1.json" -wait 100ms > "$D/j.f1.json" 2>"$D/j.f1.err"
S1=$(jsha "$(jid f1)"); [ "$S1" = "$BSHA" ] || fail "create: result sha256=$S1 want $BSHA"
sub f2 files.read "$D/f/a.bin" "" "" ""
./bin/tendril submit -config "$D/client.json" -file "$D/req.f2.json" -wait 100ms > "$D/j.f2.json" 2>/dev/null
jobstate "$(jid f2)" | python3 -c 'import json,sys,base64,pathlib,hashlib; j=json.load(sys.stdin); r=j["result"]; actual=base64.b64decode(r["content"],validate=True); expected=pathlib.Path(sys.argv[1]).read_bytes(); assert j["state"]=="succeeded" and r["encoding"]=="raw-bytes" and actual==expected and r["sha256"]==hashlib.sha256(actual).hexdigest()' "$BIN" || fail 'files.read failed byte/encoding/state verification'
ok "create+read: binary round trip preserves SHA256 exactly (raw bytes incl NUL/CRLF, not UTF-8 munged)"

# --- create over existing: native OS error stays native ----------------------
sub f3 files.write "$D/f/a.bin" "$B64" create ""
rejects_job f3 "file exists"

# --- compare-and-swap: wrong current hash conflicts, right one succeeds -----
sub f4 files.write "$D/f/a.bin" "$(python3 -c "import base64; print(base64.b64encode(b'swapped').decode())")" replace "0000000000000000000000000000000000000000000000000000000000000000"
rejects_job f4 "FILE_CONFLICT: content changed"
cmp -s "$BIN" "$D/f/a.bin" || fail "conflicted write changed the destination"
sub f5 files.write "$D/f/a.bin" "$(python3 -c "import base64; print(base64.b64encode(b'swapped').decode())")" replace "$BSHA"
./bin/tendril submit -config "$D/client.json" -file "$D/req.f5.json" -wait 100ms > "$D/j.f5.json" 2>/dev/null
S5=$(jsha "$(jid f5)"); WSHA=$(python3 -c "import hashlib; print(hashlib.sha256(b'swapped').hexdigest())")
[ "$S5" = "$WSHA" ] || fail "replace with correct precondition: sha256=$S5 want $WSHA"
ok "replace: compare-and-swap accepted only the true current hash (and rewrote the file)"

# --- replace where the file vanished: conflict, not blind create ------------
sub f6 files.write "$D/f/gone.bin" "$(python3 -c "import base64; print(base64.b64encode(b'x').decode())")" replace "$BSHA"
rejects_job f6 "FILE_CONFLICT: expected content absent"
[ ! -e "$D/f/gone.bin" ] || fail "conflicted replace created the file anyway"

# --- guarantee + mode + path rejections (protocol 400 vs endpoint tokens) ---
sub f7 files.write "$D/f/a.bin" "$B64" create "deadbeef"
rejects_submit f7 "UNSUPPORTED_GUARANTEE"
sub f8 files.write "$D/f/a.bin" "$B64" replace "zzz"
rejects_submit f8 "INVALID_FILE_WRITE"
sub f9 files.write "$D/f/a.bin" "$B64" turbo ""
# Honest class: unknown write modes die at PROTOCOL validation (submit 400),
# so the endpoint's UNSUPPORTED_WRITE_MODE default is defense-in-depth that
# the public API never reaches - the drill pins the observable class.
rejects_submit f9 "UNSUPPORTED_GUARANTEE"
sub f10 files.read "relative/path" "" "" ""
rejects_job f10 "ABSOLUTE_PATH_REQUIRED"

# --- transfers: resumable upload/download with the same compare-and-swap ----
./bin/tendril upload -config "$D/client.json" -request-id t1 -device "$DEVID" -route lab -profile operator -local "$BIN" -remote "$D/f/up.bin" -mode create > "$D/t1.json" 2>"$D/t1.err" || fail "upload failed: $(head -1 "$D/t1.err")"
sub f11 files.read "$D/f/up.bin" "" "" ""
./bin/tendril submit -config "$D/client.json" -file "$D/req.f11.json" -wait 100ms > "$D/j.f11.json" 2>/dev/null
S11=$(jsha "$(jid f11)"); [ "$S11" = "$BSHA" ] || fail "upload landed sha256=$S11 want $BSHA"
ok "transfer upload: landed bytes match the local SHA256"
# create over existing remote: native conflict again
./bin/tendril upload -config "$D/client.json" -request-id t2 -device "$DEVID" -route lab -profile operator -local "$BIN" -remote "$D/f/up.bin" -mode create > "$D/t2.json" 2>"$D/t2.err"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/t2.json" 2>/dev/null; fail "upload create over existing remote was accepted"; }
grep -qi "exists" "$D/t2.err" "$D/t2.json" 2>/dev/null || fail "upload create-over-existing lost the native error: $(head -1 "$D/t2.err") $(head -1 "$D/t2.json")"
ok "upload create over existing refused natively"
# Distinct replacement bytes make a bypassed CAS observable on disk.
REPLACEMENT="$D/f/replacement.bin"
python3 -c 'import pathlib,sys; pathlib.Path(sys.argv[1]).write_bytes(b"replacement\x00\xff"*300)' "$REPLACEMENT"
RSHA=$(lab_sha256 "$REPLACEMENT")
# replace with a wrong precondition refuses; download round trip proves bytes
./bin/tendril upload -config "$D/client.json" -request-id t3 -device "$DEVID" -route lab -profile operator -local "$REPLACEMENT" -remote "$D/f/up.bin" -mode replace -expected-sha256 1111111111111111111111111111111111111111111111111111111111111111 > "$D/t3.json" 2>"$D/t3.err"; rc=$?
[ "$rc" -ne 0 ] || fail "upload replace with wrong expected_sha256 was accepted"
grep -qF "FILE_CONFLICT" "$D/t3.err" "$D/t3.json" 2>/dev/null || fail "upload replace precondition lost the conflict token: $(head -1 "$D/t3.err") $(head -1 "$D/t3.json")"
cmp -s "$BIN" "$D/f/up.bin" || fail 'conflicted upload changed the destination'
./bin/tendril upload -config "$D/client.json" -request-id t5 -device "$DEVID" -route lab -profile operator -local "$REPLACEMENT" -remote "$D/f/up.bin" -mode replace -expected-sha256 "$BSHA" > "$D/t5.json" 2> "$D/t5.err" || fail 'valid upload replacement failed'
cmp -s "$REPLACEMENT" "$D/f/up.bin" || fail 'valid upload replacement bytes differ'
ok "upload replace preserves bytes on conflict and changes them with the correct precondition"
./bin/tendril download -config "$D/client.json" -request-id t4 -device "$DEVID" -route lab -profile operator -local "$D/f/back.bin" -remote "$D/f/up.bin" > "$D/t4.json" 2>"$D/t4.err" || fail "download failed: $(head -1 "$D/t4.err")"
DSHA=$(lab_sha256 "$D/f/back.bin"); [ "$DSHA" = "$RSHA" ] || fail "download round trip: sha256=$DSHA want $RSHA"
ok "transfer download: bytes on disk match the source SHA256"
# --- transfer list: filters, aggregates and global counts ------------------
# The four requests above leave a mixed set (succeeded uploads/downloads and
# refused finals), which is exactly what the aggregates must resolve.
./bin/tendril transfers -config "$D/client.json" > "$D/tl.all.json" 2>"$D/tl.all.err" || fail "transfer list refused: $(head -1 "$D/tl.all.err")"
TL_TOTAL=$(python3 -c "import json;print(json.load(open('$D/tl.all.json'))['total'])")
TL_CTOT=$(python3 -c "import json;print(json.load(open('$D/tl.all.json'))['counts']['total'])")
TL_ATT=$(python3 -c "import json;print(json.load(open('$D/tl.all.json'))['counts']['attention'])")
TL_ACT=$(python3 -c "import json;print(json.load(open('$D/tl.all.json'))['counts']['active'])")
TL_SUC=$(python3 -c "import json;print(json.load(open('$D/tl.all.json'))['counts']['succeeded'])")
[ "$TL_TOTAL" = "$TL_CTOT" ] || viol "unfiltered page total $TL_TOTAL disagrees with counts.total $TL_CTOT"
[ "$TL_CTOT" -ge 4 ] || viol "expected at least four retained transfers from this drill, saw $TL_CTOT: the aggregate assertions below would be vacuous"
[ $((TL_ACT + TL_ATT + TL_SUC)) -eq "$TL_CTOT" ] || viol "counts do not account for every state (active=$TL_ACT attention=$TL_ATT succeeded=$TL_SUC total=$TL_CTOT)"
# Non-vacuity of what this drill can actually produce: the two refused finals
# leave staged records, so `active` must be non-zero here. `attention` cannot be
# exercised from a drill - the broker fixes expiry at open+24h, so nothing in a
# CI run is old enough to read as expired - and it is pinned by unit tests
# instead (internal/broker/transfers_list_test.go), including that a staged
# record past its expiry stops counting as active.
[ "$TL_ACT" -ge 1 ] || viol "no staged transfer was retained by this drill; the active aggregate is untested here"
[ "$TL_ATT" -eq 0 ] || viol "this drill produced $TL_ATT attention transfers unexpectedly; the state fixture changed"
ok "transfer list carries $TL_CTOT retained transfers with counts that account for every state"

./bin/tendril transfers -config "$D/client.json" -transfer-state attention > "$D/tl.att.json" 2>"$D/tl.att.err" || fail "attention transfer page refused: $(head -1 "$D/tl.att.err")"
ATT_TOTAL=$(python3 -c "import json;print(json.load(open('$D/tl.att.json'))['total'])")
[ "$ATT_TOTAL" = "$TL_ATT" ] || viol "attention page total $ATT_TOTAL but counts.attention $TL_ATT: card and list would disagree"
BADST=$(python3 -c "
import json
rows=json.load(open('$D/tl.att.json'))['transfers']
print(','.join(sorted({r['state'] for r in rows if r['state'] not in ('failed','aborted','expired')})))")
[ -z "$BADST" ] || viol "attention page leaked transfer state(s): $BADST"
SUCIN=$(python3 -c "
import json
rows=json.load(open('$D/tl.att.json'))['transfers']
print(len([r for r in rows if r['state']=='succeeded']))")
[ "$SUCIN" = 0 ] || viol "$SUCIN completed transfers appeared in the attention page"
ok "attention transfer page matches its own count ($ATT_TOTAL) and excludes completed work"

./bin/tendril transfers -config "$D/client.json" -device "$DEVID" -transfer-state attention > "$D/tl.scoped.json" 2>/dev/null || fail "scoped attention page refused"
SC_TOTAL=$(python3 -c "import json;print(json.load(open('$D/tl.scoped.json'))['total'])")
SC_CTOT=$(python3 -c "import json;print(json.load(open('$D/tl.scoped.json'))['counts']['total'])")
[ "$SC_CTOT" = "$TL_CTOT" ] || viol "device filter rewrote the global counts ($SC_CTOT vs $TL_CTOT)"
[ "$SC_TOTAL" -le "$TL_ATT" ] || viol "scoped page ($SC_TOTAL) exceeds the unfiltered aggregate ($TL_ATT)"
./bin/tendril transfers -config "$D/client.json" -device "no-such-device" -transfer-state attention > "$D/tl.none.json" 2>/dev/null || fail "unknown-device page refused"
NT=$(python3 -c "import json;print(json.load(open('$D/tl.none.json'))['total'])")
NC=$(python3 -c "import json;print(json.load(open('$D/tl.none.json'))['counts']['total'])")
[ "$NT" = 0 ] && [ "$NC" = "$TL_CTOT" ] || viol "unknown-device page: total $NT counts.total $NC (want 0 and $TL_CTOT)"
ok "device scoping narrows the page and leaves the global counts alone"

./bin/tendril transfers -config "$D/client.json" -limit 1 > "$D/tl.one.json" 2>/dev/null || fail "one-row page refused"
[ "$(python3 -c "import json;d=json.load(open('$D/tl.one.json'));print(len(d['transfers']))")" = 1 ] || viol "limit=1 did not return one row"
[ "$(python3 -c "import json;print(json.load(open('$D/tl.one.json'))['total'])")" = "$TL_CTOT" ] || viol "paging changed the reported total"
./bin/tendril transfers -config "$D/client.json" -direction download > "$D/tl.dl.json" 2>/dev/null || fail "direction page refused"
DLOC=$(python3 -c "
import json
rows=json.load(open('$D/tl.dl.json'))['transfers']
print(len([r for r in rows if r['direction']!='download']))")
[ "$DLOC" = 0 ] || viol "$DLOC rows escaped the direction filter"
ok "page size and direction filters hold without moving the totals"

./bin/tendril transfers -config "$D/client.json" -transfer-state attantion > "$D/tl.bad.json" 2>"$D/tl.bad.err"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/tl.bad.json"; fail "near-miss transfer state was accepted"; }
grep -qi "unknown transfer state" "$D/tl.bad.err" "$D/tl.bad.json" 2>/dev/null || fail "near-miss state lost the broker token: $(head -1 "$D/tl.bad.err")"
./bin/tendril transfers -config "$D/client.json" -direction uplad > "$D/tl.bad2.json" 2>"$D/tl.bad2.err"; rc=$?
[ "$rc" -ne 0 ] || fail "near-miss direction was accepted"
grep -qi "unknown transfer direction" "$D/tl.bad2.err" "$D/tl.bad2.json" 2>/dev/null || fail "near-miss direction lost the broker token: $(head -1 "$D/tl.bad2.err")"
ok "typoed state and direction refuse with the broker's own tokens"

echo "FILES-TRANSFER-DRILL: byte-exact IO, compare-and-swap conflicts, protocol-vs-endpoint rejection classes all pinned"
