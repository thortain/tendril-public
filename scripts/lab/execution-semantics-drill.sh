#!/usr/bin/env bash
# Execution-semantics drill (#5 rehearsal; run it on any POSIX endpoint host —
# macOS dev hosts, Ubuntu, Termux — to fill that platform's row of the
# EXEC matrix; the Windows row needs the same cases through PowerShell-side
# execution on a Windows host).
#
# Cases asserted against the IMPLEMENTED contract (verbatim fields):
#   1 literal special characters + Unicode through argv into a written file,
#     verified by sha256 readback on the endpoint (argv, not shell string, is
#     the transport: no quoting games);
#   2 nonzero exit: state failed, exit_code carried, stderr verbatim;
#   3 unavailable interpreter: failed with the OS's own not-found error;
#   4 permission denial: failed, "Permission denied" surfaced from the OS;
#   5 non-UTF-8 bytes round-trip exactly, encoding reported as raw-bytes;
#   6 bounded output: > 256 KiB captured truncated=true at exactly the cap;
#   7 timeout: state timed_out with observed termination.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-exec-semantics || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
CIDR=$(lab_cidr)
export PATH=/opt/homebrew/bin:$PATH
mkdir -p "$D" "$D/ep" "$D/src"
[ -e "$D/client.json" ] && { echo "scratch $D not empty; clear it or set TENDRIL_DRILL_DIR"; exit 1; }
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
lab_ports free_listen free_api
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$free_listen}
API_PORT=${TENDRIL_DRILL_API:-$free_api}
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }

start_host(){ lab_start host ./bin/tendril-host -config "$D/host/host.json"; for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && return; sleep 0.25; done; fail "host never ready"; }
start_ep(){ lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; }

./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
start_host
printf '{"name":"exec-sem","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"exec-sem","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
start_ep
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='exec-sem' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
printf '%s' "$DEVID" > "$D/devid.txt"
ok "endpoint online: $DEVID"

# generic submit: $1 name, request JSON on stdin file
runjob(){   # request JSON must already exist at $D/rq.<name>.json
  ./bin/tendril submit -config "$D/client.json" -file "$D/rq.$1.json" -wait 12s > "$D/rq.$1.out" 2>"$D/rq.$1.err"
  jid=$(python3 -c "import json; print(json.load(open('$D/rq.$1.out')).get('job_id',''))" 2>/dev/null)
  [ -n "$jid" ] || { cat "$D/rq.$1.err" | head -2; fail "job $1 produced no job id"; }
  ./bin/tendril job -config "$D/client.json" -id "$jid" -wait 15s > "$D/rq.$1.out" 2>/dev/null; }
state_of(){ python3 -c "import json; print(json.load(open('$D/rq.$1.out')).get('state',''))" 2>/dev/null; }
field(){ python3 -c "
import json
j=json.load(open('$D/rq.$1.out')); r=j.get('result') or {}
print(r.get('$2',''))" 2>/dev/null; }
b64b(){ # job field -> decoded text
python3 -c "
import json,base64
j=json.load(open('$D/rq.$1.out')); r=j.get('result') or {}
print(base64.b64decode(r.get('$2') or '').decode('utf-8','replace'))" 2>/dev/null; }
b64x(){ # job field -> hex of exact bytes
python3 -c "
import json,base64
j=json.load(open('$D/rq.$1.out')); r=j.get('result') or {}
print(base64.b64decode(r.get('$2') or '').hex())" 2>/dev/null; }

# 1 literal argv: Unicode + shell-metacharacters, written via "$1"/"$2"
python3 - "$D" <<'PY'
import json,sys
d=sys.argv[1]
weird='uni-\u00e9\u4e2d\u6587-\u2603 $x; `bt` | & "q" \t'
json.dump({"request_id":"argv1","device_id":open(d+'/devid.txt').read().strip(),"route":"lab","profile":"operator","operation":"exec",
 "executable":"/bin/sh","args":["-c",'printf %s "$1" > "$2"; shasum -a 256 "$2" 2>/dev/null || sha256sum "$2"',"x"],
 "timeout_ms":20000},open(d+'/rq.argv1.json','w'))
PY
python3 - "$D" <<'PY'
import json,sys
d=sys.argv[1]
weird='uni-\u00e9\u4e2d\u6587-\u2603 $x; `bt` | & "q" \t'
r=json.load(open(d+'/rq.argv1.json'))
r['args']=["-c",'printf %s "$1" > "$2"; cat "$2"',"positional-arg-0",weird,d+'/src/weirdfile']
json.dump(r,open(d+'/rq.argv1.json','w'))
PY
runjob argv1
[ "$(state_of argv1)" = succeeded ] || fail "argv job state=$(state_of argv1): $(b64b argv1 stderr)"
# hash what the endpoint streamed BACK on stdout (its own cat of the file)
# and what the endpoint's filesystem now holds: both must equal the input
# bytes' hash — transport and persistence both verified.
in_hash=$(python3 -c "print(__import__('hashlib').sha256('uni-\u00e9\u4e2d\u6587-\u2603 \$x; \`bt\` | & \"q\" \t'.encode()).hexdigest())")
ret_hash=$(python3 -c "
import json,base64,hashlib
r=json.load(open('$D/rq.argv1.out')).get('result') or {}
print(hashlib.sha256(base64.b64decode(r.get('stdout') or '')).hexdigest())")
disk_hash=$(python3 -c "import hashlib; print(hashlib.sha256(open('$D/src/weirdfile','rb').read()).hexdigest())")
[ "$ret_hash" = "$in_hash" ] && [ "$disk_hash" = "$in_hash" ] || fail "argv literal hash mismatch: returned=$ret_hash disk=$disk_hash input=$in_hash"
head -c 100 "$D/src/weirdfile" | LC_ALL=C od -An -c | head -2 | grep -q '\$' || fail "literal metacharacters not preserved"
ok "case 1: literal Unicode/metacharacter argv wrote byte-exact file (sha256 $in_hash matches returned bytes AND disk contents)"

# 2 nonzero exit
cat > "$D/rq.exit7.json" <<EOF
{"request_id":"exit7","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","echo bad-news >&2; exit 7"],"timeout_ms":10000}
EOF
runjob exit7
[ "$(state_of exit7)" = failed ] && [ "$(field exit7 exit_code)" = 7 ] && b64b exit7 stderr | grep -q bad-news || fail "nonzero exit: state=$(state_of exit7) exit=$(field exit7 exit_code) stderr=[$(b64b exit7 stderr)]"
ok "case 2: nonzero exit -> failed, exit_code=7, stderr verbatim"

# 3 unavailable interpreter
cat > "$D/rq.nosuch.json" <<EOF
{"request_id":"nosuch","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/no/such/interpreter","args":["-c","true"],"timeout_ms":10000}
EOF
runjob nosuch
errtxt=$(python3 -c "import json; print((json.load(open('$D/rq.nosuch.out')).get('result') or {}).get('error',''))" 2>/dev/null)
[ "$(state_of nosuch)" = failed ] && { echo "$errtxt" | grep -qi "no such file"; } || fail "unavailable interpreter: state=$(state_of nosuch) error=$errtxt"
ok "case 3: unavailable interpreter -> failed with the OS not-found error verbatim ($errtxt)"

# 4 permission denial
printf 'secret\n' > "$D/src/noperm.txt"; chmod 000 "$D/src/noperm.txt"
cat > "$D/rq.perm.json" <<EOF
{"request_id":"perm","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/cat","args":["$D/src/noperm.txt"],"timeout_ms":10000}
EOF
runjob perm
[ "$(state_of perm)" = failed ] && b64b perm stderr | grep -qi "permission denied" || fail "permission denial: state=$(state_of perm) stderr=$(b64b perm stderr)"
ok "case 4: permission denied surfaced accurately from the OS"
chmod 644 "$D/src/noperm.txt"

# 5 non-UTF-8 bytes round-trip
cat > "$D/rq.bytes.json" <<EOF
{"request_id":"bytes","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","printf '\\\\377\\\\376ok\\\\000end'"],"timeout_ms":10000}
EOF
runjob bytes
hex=$(b64x bytes stdout); enc=$(field bytes encoding)
[ "$hex" = "fffe6f6b00656e64" ] && [ "$enc" = raw-bytes ] || fail "byte round-trip: got $hex enc=$enc"
ok "case 5: invalid-UTF-8 bytes (0xff 0xfe 0x00) round-trip exactly; encoding=raw-bytes"

# 6 bounded output at protocol cap
cat > "$D/rq.bound.json" <<EOF
{"request_id":"bound","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","dd if=/dev/zero bs=1024 count=600 2>/dev/null | tr '\\\\0' 'z'"],"timeout_ms":30000}
EOF
runjob bound
tr=$(field bound truncated); n=$(python3 -c "
import json,base64
r=json.load(open('$D/rq.bound.out')).get('result') or {}
print(len(base64.b64decode(r.get('stdout') or '')))" 2>/dev/null)
[ "$tr" = True ] && [ "$n" = 262144 ] || fail "bounded output: truncated=$tr captured=$n (want True at exactly 262144)"
ok "case 6: 600 KiB of output -> truncated=true with exactly 262144 captured bytes"

# 7 timeout
cat > "$D/rq.tmo.json" <<EOF
{"request_id":"tmo","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","sleep 30"],"timeout_ms":1500}
EOF
runjob tmo
st=$(state_of tmo); term=$(field tmo termination)
[ "$st" = timed_out ] && [ -n "$term" ] || fail "timeout: state=$st termination=$term"
ok "case 7: 1.5s deadline on a 30s sleep -> timed_out, termination recorded ($term)"
# --- captured output as files: the CLI must not force a base64 dance --------
# Uses the jobs already produced above (case 1 byte-exact argv, case 2 stderr,
# case 7 timed_out) so the check sits on real captured device output.
JID1=$(python3 -c "import json;print(json.load(open('$D/rq.argv1.out')).get('job_id',''))")
[ -n "$JID1" ] || fail "case 1 job id missing; the result-file check would be vacuous"
./bin/tendril job -config "$D/client.json" -id "$JID1" -result-dir "$D/res" > "$D/res1.sum" 2>"$D/res1.err" || fail "job -result-dir refused: $(head -1 "$D/res1.err")"
RF="$D/res/$JID1.stdout"
[ -f "$RF" ] || fail "no stdout file written for $JID1 (dir listing: $(ls "$D/res" 2>&1 | tr '\n' ' '))"
file_hash=$(python3 -c "import hashlib,sys;print(hashlib.sha256(open(sys.argv[1],'rb').read()).hexdigest())" "$RF")
[ "$file_hash" = "$in_hash" ] || viol "result file bytes differ from captured bytes: file=$file_hash captured=$in_hash"
grep -q '"encoding"' "$D/res1.sum" || viol "summary lost the declared encoding: $(tr -d '\n' < "$D/res1.sum")"
grep -q '"captured"' "$D/res1.sum" || viol "summary does not name the streams it wrote"
python3 -c "
import os,sys
m=os.stat(sys.argv[1]).st_mode & 0o177
sys.exit(0 if m==0 else 1)" "$RF" || viol "captured output file is group/world readable: $(python3 -c "import os,sys;print(oct(os.stat(sys.argv[1]).st_mode & 0o777))" "$RF")"
ok "result-dir: case 1 stdout written byte-exact (sha256 $file_hash), encoding named, owner-only mode"

JID7=$(python3 -c "import json;print(json.load(open('$D/rq.exit7.out')).get('job_id',''))")
[ -n "$JID7" ] || fail "case 2 job id missing"
./bin/tendril job -config "$D/client.json" -id "$JID7" -result-dir "$D/res" > "$D/res7.sum" 2>/dev/null || fail "job -result-dir refused for a failed job"
python3 -c "
import sys
b=open(sys.argv[1],'rb').read()
sys.exit(0 if b==b'bad-news\n' else 1)" "$D/res/$JID7.stderr" || fail "stderr bytes changed on disk: $(LC_ALL=C od -c "$D/res/$JID7.stderr" | head -2)"
grep -q '"exit_code": 7' "$D/res7.sum" || viol "summary lost the exit code of the failed job: $(tr -d '\n' < "$D/res7.sum")"
ok "result-dir: a failed job's stderr lands byte-exactly and its exit code is in the summary"

# An unsettled job has no captured output: the CLI must refuse rather than
# write an empty file that looks like a clean empty result.
cat > "$D/rq.unsettled.json" <<EOF
{"request_id":"unsettled-res","device_id":"$DEVID","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","sleep 6"],"timeout_ms":20000}
EOF
./bin/tendril submit -config "$D/client.json" -file "$D/rq.unsettled.json" -wait 300ms > "$D/rq.unsettled.out" 2>/dev/null || fail "long job not accepted"
JIDU=$(python3 -c "import json;print(json.load(open('$D/rq.unsettled.out')).get('job_id',''))")
[ -n "$JIDU" ] || fail "unsettled job id missing"
./bin/tendril job -config "$D/client.json" -id "$JIDU" -wait 200ms -result-dir "$D/res-late" > "$D/resu.out" 2>"$D/resu.err"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/resu.out"; fail "result-dir accepted a still-running job"; }
grep -qi "no captured output exists" "$D/resu.err" "$D/resu.out" 2>/dev/null || fail "unsettled refusal lost its reason: $(head -1 "$D/resu.err")"
[ -d "$D/res-late" ] && fail "refused call created a result directory anyway"
./bin/tendril cancel -config "$D/client.json" -id "$JIDU" >/dev/null 2>&1
ok "result-dir: a running job refuses with its reason and writes nothing"

echo "EXEC-SEMANTICS-DRILL: POSIX endpoint semantics verified against this host's OS"
echo "note: this script's OS-specific bits are only the sh/cat binaries and the 'Permission denied'/'No such file' strings; on other POSIX endpoints (Ubuntu, Termux) it runs unchanged. The Windows row needs the equivalent cases through the Windows endpoint."
