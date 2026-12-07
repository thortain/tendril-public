#!/usr/bin/env bash
# MCP stdio drill (#6 rehearsal; dev host, disposable lab only).
#
# Drives the real tendril-mcp binary over its REAL stdio transport with raw
# JSON-RPC lines - no LLM, no Codex. Protocol-level evidence for the
# LOOP-01 tool-surface pieces an agent relies on: initialize handshake,
# tools/list surface, device-scoped exec with durable job handles, bounded
# output cursors (4096-byte windows + next_offset), Unicode file round-trip,
# explicit create-mode refusal, and durable status fetched from a SECOND
# MCP process (outliving the session that started it). This complements -
# never replaces - the native Codex/MCP session captures, which stay the
# acceptance act for LOOP-01.
set -u
T=$(cd -- "$(dirname -- "$0")/../.." && pwd)
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-mcp-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
export PATH=/opt/homebrew/bin:$PATH
mkdir -p "$D/ep"
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }

./bin/tendril init -out "$D/client.json" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"
for i in $(seq 1 40); do ./bin/tendril devices -config "$D/client.json" >/dev/null 2>&1 && break; sleep 0.25; done
printf '{"name":"mcp-lab","route":"lab","profile":"operator","capabilities":["exec","files.read","files.write","transfer","terminal"]}' > "$D/spec.json"
./bin/tendril enroll -config "$D/client.json" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"mcp-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$D/client.json" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='mcp-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never online"
ok "endpoint online: $DEVID"

# ---- pass 1: one MCP stdio session, raw JSON-RPC ---------------------------
python3 - "$D" "$DEVID" > "$D/mcp.out" 2> "$D/mcp.err" <<'PY'
import json,sys,subprocess,time,threading
d,devid=sys.argv[1],sys.argv[2]
p=subprocess.Popen(['./bin/tendril-mcp','-config',d+'/client.json'],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
resp={}
def rd():
    for line in p.stdout:
        line=line.strip()
        if not line.startswith('{'): continue
        try: m=json.loads(line)
        except Exception: continue
        if 'id' in m: resp[m['id']]=line
threading.Thread(target=rd,daemon=True).start()
def send(o): p.stdin.write(json.dumps(o)+"\n"); p.stdin.flush()
def wait(i,timeout=20):
    t0=time.time()
    while i not in resp and time.time()-t0<timeout: time.sleep(0.05)
    return i in resp
send({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"lab-drill","version":"0"}}})
assert wait(1), "initialize got no reply"
send({"jsonrpc":"2.0","method":"notifications/initialized"})
send({"jsonrpc":"2.0","id":2,"method":"tools/list"}); assert wait(2), "tools/list timeout"
send({"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"devices","arguments":{}}}); assert wait(3), "devices timeout"
send({"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"exec","arguments":{"device_id":devid,"route":"lab","profile":"operator","executable":"/bin/sh","args":["-c","printf mcp-exec-ok"],"request_id":"mcp-exec-1"}}}); assert wait(4,25), "exec timeout"
send({"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"exec","arguments":{"device_id":devid,"route":"lab","profile":"operator","executable":"/bin/sh","args":["-c","i=0; while [ $i -lt 6000 ]; do printf 'M%04d-' $i; i=$((i+1)); done; sleep 5"],"request_id":"mcp-big-1","timeout_ms":30000}}}); assert wait(5,30), "long exec timeout"
send({"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"files_write","arguments":{"device_id":devid,"route":"lab","profile":"operator","path":d+"/mcp-unicode.txt","content":"h\u00e9llo \u4e2d\u6587 \u2603","mode":"create"}}}); assert wait(6,20), "files_write timeout"
send({"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"files_read","arguments":{"device_id":devid,"route":"lab","profile":"operator","path":d+"/mcp-unicode.txt"}}}); assert wait(7,20), "files_read timeout"
send({"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"files_write","arguments":{"device_id":devid,"route":"lab","profile":"operator","path":d+"/mcp-unicode.txt","content":"x","mode":"create"}}}); assert wait(8,20), "create-refusal timeout"
for i in sorted(resp): sys.stdout.write(resp[i]+"\n")
p.stdin.close(); p.wait(timeout=5)
PY
[ $? -eq 0 ] || { cat "$D/mcp.err" | tail -3; fail "mcp pass1 crashed"; }
[ -s "$D/mcp.out" ] || fail "tendril-mcp produced no stdout: $(head -2 "$D/mcp.err")"

python3 - "$D" "$DEVID" <<'PY' || fail "MCP pass1 assertions failed"
import json,sys
d,devid=sys.argv[1],sys.argv[2]
lines=[json.loads(l) for l in open(d+'/mcp.out') if l.strip().startswith('{')]
byid={m.get('id'):m for m in lines if 'id' in m}
def sc(i):
    r=byid.get(i,{}).get('result') or {}
    return r.get('structuredContent') or {}
fails=[]
init=byid.get(1,{}).get('result') or {}
if 'protocolVersion' not in init: fails.append('initialize: no protocolVersion in result')
else: print(f"ok: mcp initialize negotiated protocolVersion={init['protocolVersion']}")
names=sorted(t['name'] for t in (byid.get(2,{}).get('result') or {}).get('tools',[]))
need={'devices','exec','files_read','files_write','job','cancel','transfer_upload','transfer_download','session_status','transfer_status'}
missing=need-set(names)
if missing: fails.append(f'tools/list missing {sorted(missing)}; got {names}')
else: print(f'ok: tools/list exposes the full tool surface ({len(names)} tools)')
devs=(sc(3)).get('devices') or []
me=next((x for x in devs if isinstance(x,dict) and x.get('device_id')==devid),None)
if not me or not me.get('online'): fails.append(f'devices tool: lab endpoint not reported online: {devs}')
else: print(f"ok: devices tool reports device_id, route={me.get('route')}, online=True")
j4=sc(4)
if j4.get('job_id') and j4.get('state')=='succeeded' and 'mcp-exec-ok' in (j4.get('stdout') or ''):
    print(f"ok: exec tool returned durable succeeded job {j4['job_id']} (device_id/route/profile/identity present={bool(j4.get('identity'))})")
else: fails.append(f'exec tool view wrong: {str(j4)[:200]}')
j5=sc(5)
if not j5.get('job_id'): fails.append(f'long exec produced no job handle: {j5}')
else:
    open(d+'/bigid.txt','w').write(j5['job_id'])
    print(f"ok: long exec returned durable job handle {j5['job_id']} (state at return: {j5['state']})")
if byid.get(6,{}).get('result',{}).get('isError'): fails.append(f'files_write create failed: {sc(6)}')
r7=sc(7)
if 'héllo 中文 \u2603' in (r7.get('content') or ''): print('ok: files_write/files_read round-trip Unicode through MCP tools')
else: fails.append(f'files_read mismatch: {str(r7)[:120]!r}')
c8=byid.get(8,{})
r8=c8.get('result') or {}
sc8=r8.get('structuredContent') or {}
blob=json.dumps(r8)
if sc8.get('state')=='failed' and 'file exists' in str(sc8.get('error') or ''):
    print('ok: files_write mode=create over an existing path reports a durable failed job with "file exists" (no silent overwrite)')
elif r8.get('isError') or 'EXISTS' in blob or 'CONFLICT' in blob:
    print('ok: files_write mode=create on an existing path errors explicitly')
else: fails.append(f'mode=create over existing did not error: {blob[:160]}')
if fails:
    print('\n'.join('FAIL: '+f for f in fails)); sys.exit(1)
PY

# ---- pass 2: a SECOND mcp process fetches the job by id, bounded pages -----
BIG=$(cat "$D/bigid.txt" 2>/dev/null)
[ -n "$BIG" ] || fail "no durable job handle captured"
python3 - "$D" "$BIG" <<'PY' || fail "MCP pass2 failed"
import json,sys,subprocess,time,threading
d,bigid=sys.argv[1],sys.argv[2]
p=subprocess.Popen(['./bin/tendril-mcp','-config',d+'/client.json'],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
resp={}
def rd():
    for line in p.stdout:
        line=line.strip()
        if not line.startswith('{'): continue
        try: m=json.loads(line)
        except Exception: continue
        if 'id' in m: resp[m['id']]=line
threading.Thread(target=rd,daemon=True).start()
def send(o): p.stdin.write(json.dumps(o)+"\n"); p.stdin.flush()
def wait(i,timeout=20):
    t0=time.time()
    while i not in resp and time.time()-t0<timeout: time.sleep(0.05)
    return i in resp
send({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"lab-drill","version":"0"}}}); assert wait(1)
send({"jsonrpc":"2.0","method":"notifications/initialized"})
send({"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"job","arguments":{"job_id":bigid,"offset":0}}}); assert wait(2,25)
time.sleep(6)
send({"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"job","arguments":{"job_id":bigid,"offset":2000}}}); assert wait(3,25)
out="\n".join(resp[i] for i in sorted(resp))
p.stdin.close(); p.wait(timeout=5)

lines=[json.loads(l) for l in out.splitlines() if l.strip().startswith('{')]
byid={m.get('id'):m for m in lines if 'id' in m}
def sc(i):
    r=byid.get(i,{}).get('result') or {}
    return r.get('structuredContent') or {}
j2,j3=sc(2),sc(3)
fails=[]
if not j2.get('job_id') or j2.get('job_id')!=bigid: fails.append(f'second MCP process could not fetch job by id: {str(j2)[:150]}')
p0,p3=j2.get('stdout') or '',j3.get('stdout') or ''
if not p0.startswith('M0000-'): fails.append(f'page at offset 0 wrong head: {p0[:20]!r}')
if j2.get('next_offset')!=4096 and len(p0)>=4096: fails.append(f'no next_offset cursor: len={len(p0)} next={j2.get("next_offset")}')
if len(p0)!=4096: fails.append(f'page size not the 4096 cursor window: {len(p0)}')
if p3 and p3!=p0 and 'M03' in p3: print(f'ok: bounded cursors verified - offset 0 -> 4096-byte window with next_offset={j2.get("next_offset")}; offset 2000 -> different window (head {p3[:14]!r})')
else: fails.append(f'offset 2000 page wrong: {p3[:40]!r} vs p0 head {p0[:10]!r}')
if j3.get('state') and j3.get('state')=='succeeded': print('ok: durable job fetched and completed in a separate MCP process (state=succeeded)')
else: fails.append(f'job state in second process: {j3.get("state")}')
if fails:
    print('\n'.join('FAIL: '+f for f in fails)); sys.exit(1)
print('PASS2-DONE')
PY
ok "durable-job pagination verified across two independent MCP stdio sessions"
echo "MCP-STDIO-DRILL: raw JSON-RPC over stdio exercised the LOOP-01 tool surface end-to-end (no LLM in the loop)"
echo "note: protocol-level evidence only; the LOOP-01 box stays uncaptured until the native Codex/MCP session runs on each platform."
