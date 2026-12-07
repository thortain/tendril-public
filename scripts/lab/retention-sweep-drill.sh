#!/usr/bin/env bash
# Retention-sweep drill (#7 durable job records, #6 operator surface).
#
# The broker sweeps its own job store at startup and every six hours: terminal
# records older than retention_hours are deleted, non-terminal records are not,
# and the documents state that a request whose broker record has been swept may
# be accepted again as new work. Unit tests cover the counting. This drill
# rehearses what the operator and the device actually experience afterwards:
#   S1 a real job runs exactly once and is retained;
#   S2 ageing two records (one terminal, one queued) and restarting the broker
#      sweeps the terminal one at startup, keeps the aged QUEUED one, and
#      answers the swept id with the mapped "job not found" refusal;
#   S3 resubmitting that same request id IS accepted by the broker again, but the
#      endpoint's durable journal replays the stored record instead of executing
#      it again (the side-effect counter proves it), and the record returns to
#      broker history under its original id;
#   S4 after a second sweep AND deliberate destruction of this lab endpoint's
#      journal, the same request id DOES execute a second time: the replay
#      protection lives in the journal, and the documents' warning about deleting
#      a ledger is shown rather than asserted.
#   S5 counts stay honest across the churn;
#   S6 the ordinary path: with journal_retention_hours=1 a FRESH acknowledged
#      record survives (control), the aged one is pruned at startup, and once the
#      broker window has also passed the same request id executes a third time -
#      no ledger destroyed anywhere.
#   S8 pressure compacts oldest settled results but preserves request receipts;
#   S9 commands run at the full-result cap and retries remain single execution,
#      including broker reconnect; protected work still refuses admission;
#   S10 protected bytes refuse admission independently of the count, with a
#      distinct reason; completed bytes can be reclaimed without raising limits;
#   S7 the records the pruning condition protects: a job killed mid-run leaves a
#      non-terminal journal record that is never pruned however old it gets, the
#      device never re-invokes it, and acknowledgment/age alone never resolves
#      its unknown outcome. S6 supplies the resolved-history pruning control.
#
# Ageing is done by editing this drill's throwaway SQLite store, because there
# is no supported way to backdate a job and the sweep keys off the stored
# Updated timestamp. Only the scratch database is touched - never an installed
# broker's store.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-retention-drill || exit 1
D=$SCRATCH
lab_force_fail
LISTEN_IP=$(lab_listen_ip)
if [ -z "$LISTEN_IP" ]; then echo "DRILL-FAIL: no private IPv4 on this host; set TENDRIL_DRILL_IP"; exit 1; fi
CIDR=$(lab_cidr)
lab_ports p1 p2 || exit 1
LISTEN_PORT=${TENDRIL_DRILL_PORT:-$p1}
API_PORT=${TENDRIL_DRILL_API:-$p2}
T=$lab_T
mkdir -p "$D/ep"
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }
CFG="$D/client.json"
SIDE="$D/side.A"
DB="$D/host/host.db"
# Use the same Python SQLite module as the bulk fixtures below. Opening in
# mode=rw refuses to create a new store if this drill's scratch path is wrong.
db_query(){ python3 - "$DB" "$1" <<'DBQUERY'
import pathlib, sqlite3, sys
uri = pathlib.Path(sys.argv[1]).resolve(strict=True).as_uri() + '?mode=rw'
value = None
with sqlite3.connect(uri, uri=True) as con:
    cur = con.execute(sys.argv[2])
    if cur.description:
        value = cur.fetchone()[0]
if value is not None:
    print(value)
DBQUERY
}
age_records(){ python3 - "$DB" "$@" <<'DBAGE'
import pathlib, sqlite3, sys
uri = pathlib.Path(sys.argv[1]).resolve(strict=True).as_uri() + '?mode=rw'
ids = sys.argv[2:]
if not ids:
    raise SystemExit('age_records requires request IDs')
with sqlite3.connect(uri, uri=True) as con:
    cur = con.execute(
        "UPDATE jobs SET data=json_set(data,'$.updated',?) WHERE request_id IN ("
        + ','.join('?' for _ in ids) + ')', ['2020-01-01T00:00:00Z', *ids])
    changed = cur.rowcount
print(changed)
DBAGE
}
runs(){ printf '%s' "$(wc -l < "$SIDE" 2>/dev/null | tr -d ' ')"; }
jstate(){ ./bin/tendril job -config "$CFG" -id "$1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null; }
wait_terminal(){ local s=""; for i in $(seq 1 30); do s=$(jstate "$1"); case "$s" in succeeded|failed|cancelled|timed_out|expired|outcome_unknown) break;; esac; sleep 1; done; printf '%s' "$s"; }
api_up(){ for i in $(seq 1 40); do ./bin/tendril devices -config "$CFG" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }
dev_id(){ ./bin/tendril devices -config "$CFG" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='ret-lab' and x.get('online')),''))" 2>/dev/null; }
req(){ printf '{"request_id":"%s","device_id":"%s","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","%s"],"timeout_ms":%s}' "$1" "$DEVID" "$2" "$3"; }
submit(){ local tag=$1 body=$2; printf '%s' "$body" > "$D/req.$tag.json"; ./bin/tendril submit -config "$CFG" -file "$D/req.$tag.json" -wait 100ms > "$D/j.$tag.json" 2>"$D/j.$tag.err"; }
jid(){ python3 -c "import json,sys; print(json.load(open('$1')).get('job_id',''))" 2>/dev/null; }
# History is read through the raw authenticated API rather than the CLI listing
# verb, so this drill rehearses the broker storage contract on its own and does
# not depend on any particular CLI build.
api_jobs(){ python3 - "$D" <<'APIPY'
import json,sys,os,ssl,urllib.request
d=sys.argv[1]
c=json.load(open(os.path.join(d,'client.json')))
tok=open(c['token_file']).read().strip()
ctx=ssl.create_default_context(cafile=c['ca_file'])
req=urllib.request.Request(c['url']+'/v1/jobs?limit=100',headers={'Host':'tendril.test','Authorization':'Bearer '+tok})
r=json.load(urllib.request.urlopen(req,timeout=10,context=ctx))
print(r['total'], r.get('counts',{}).get('total',''), ' '.join(j['job_id'] for j in r['jobs']))
APIPY
}
api_job(){ python3 - "$D" "$1" <<'APIPY2'
import json,sys,os,ssl,urllib.request,urllib.error
d,jid=sys.argv[1],sys.argv[2]
c=json.load(open(os.path.join(d,'client.json')))
tok=open(c['token_file']).read().strip()
ctx=ssl.create_default_context(cafile=c['ca_file'])
req=urllib.request.Request(c['url']+'/v1/jobs/'+jid,headers={'Host':'tendril.test','Authorization':'Bearer '+tok})
try:
    r=urllib.request.urlopen(req,timeout=10,context=ctx)
    print(r.status, r.read().decode('utf-8','replace').strip())
except urllib.error.HTTPError as e:
    print(e.code, e.read().decode('utf-8','replace').strip())
APIPY2
}

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$CFG" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api never up"
printf '{"name":"ret-lab","route":"lab","profile":"operator","capabilities":["exec"]}' > "$D/spec.json"
./bin/tendril enroll -config "$CFG" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"ret-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "lab endpoint never came online"

# S1: a real job with an observable side effect, plus a second terminal record
# that must survive untouched.
submit A "$(req sweep-A "echo run >> $SIDE; echo a-out" 15000)"
JA=$(jid "$D/j.A.json"); [ -n "$JA" ] || fail "job A produced no id: $(head -1 "$D/j.A.err")"
ST=$(wait_terminal "$JA"); [ "$ST" = succeeded ] || fail "job A ended $ST"
submit B "$(req sweep-B "echo b-out" 15000)"
JB=$(jid "$D/j.B.json"); [ -n "$JB" ] || fail "job B produced no id"
ST=$(wait_terminal "$JB"); [ "$ST" = succeeded ] || fail "job B ended $ST"
[ "$(runs)" = 1 ] || viol "job A did not execute exactly once before any sweeping (side-effects $(runs))"
ok "S1: job A ran once with a counted side effect and both terminal records are retained"

# An offline-queued job ages too, and must NOT be swept: non-terminal records
# are never deleted, however old they are.
kill -9 "$EPPID" 2>/dev/null; wait "$EPPID" 2>/dev/null
sleep 1
printf '{"request_id":"sweep-C","device_id":"%s","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","sleep 4"],"timeout_ms":30000,"queue_if_offline":true,"queue_ttl_ms":3600000}' "$DEVID" > "$D/req.C.json"
./bin/tendril submit -config "$CFG" -file "$D/req.C.json" -wait 100ms > "$D/j.C.json" 2>"$D/j.C.err" || fail "queued submit while offline refused: $(head -1 "$D/j.C.err")"
JC=$(jid "$D/j.C.json"); [ -n "$JC" ] || fail "queued job produced no id"
[ "$(jstate "$JC")" = queued ] || viol "the offline job was not queued (state $(jstate "$JC"))"

# Age both records in the scratch store, then restart the broker: the sweep runs
# at startup, so no six-hour wait is needed to observe it.
kill "$HOSTPID" 2>/dev/null; wait "$HOSTPID" 2>/dev/null
[ -f "$DB" ] || fail "broker store not where the drill expects it: $DB"
aged=$(age_records sweep-A sweep-C) || fail "could not age the scratch records"
[ "$aged" = 2 ] || viol "expected to age 2 records in the scratch store, aged $aged"
lab_start host2 ./bin/tendril-host -config "$D/host/host.json"; HOST2PID=$LAB_LAST_PID
api_up || fail "api never up after the restart"
grep -q "retention swept jobs=" "$SCRATCH/host2.log" || viol "the restarted broker never reported a retention sweep: $(tail -3 "$SCRATCH/host2.log")"

# S2: what the operator sees afterwards.
read -r TOT CNT IDS <<<"$(api_jobs)"
[ "$TOT" = 2 ] || viol "after the sweep the history page held $TOT rows, want the fresh terminal and the aged queued pair ($IDS)"
[ "$CNT" = 2 ] || viol "counts.total ($CNT) disagrees with the page total ($TOT) after a sweep"
case " $IDS " in *" $JA "*) viol "the swept terminal record is still listed";; esac
case " $IDS " in *" $JB "*) : ;; *) viol "the fresh terminal record was swept away";; esac
case " $IDS " in *" $JC "*) : ;; *) viol "the aged QUEUED record was swept; non-terminal records are never deleted";; esac
read -r GCODE GBODY <<<"$(api_job "$JA")"
[ "$GCODE" = 404 ] || viol "the swept id answered HTTP $GCODE instead of 404: $GBODY"
printf '%s' "$GBODY" | grep -qi "job not found" || viol "the swept id lost the mapped refusal: $GBODY"
./bin/tendril job -config "$CFG" -id "$JA" > "$D/gone.out" 2>"$D/gone.err"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/gone.out"; fail "the CLI reported the swept id as a record"; }
[ "$(jstate "$JC")" = queued ] || viol "the aged queued record changed state while its device was away ($(jstate "$JC"))"
[ "$(runs)" = 1 ] || viol "the sweep executed job A again (side-effects $(runs))"
ok "S2: startup sweep deleted the aged terminal record, kept the aged queued one, and refuses the swept id as job not found"

# S3: the consequence the documents warn about, shown on the device rather than
# asserted in prose. The same request id comes back after the sweep.
lab_start ep2 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP2PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never came back for the resubmission phase"
submit A2 "$(req sweep-A "echo run >> $SIDE; echo a-out" 15000)"
JA2=$(jid "$D/j.A2.json")
[ -n "$JA2" ] || fail "resubmission of a swept request id was refused: $(head -1 "$D/j.A2.err")"
ST=$(wait_terminal "$JA2"); [ "$ST" = succeeded ] || fail "the resubmitted job ended $ST"
[ "$(runs)" = 1 ] || viol "the device re-executed work whose record the broker had swept (side-effects $(runs)) - endpoint-side replay did not close it"
[ "$JA2" = "$JA" ] || viol "resubmission produced a new job id ($JA2, original $JA) while side-effects stayed 1: the replay path changed shape"
read -r T3 _ I3 <<<"$(api_jobs)"
case " $I3 " in *" $JA "*) : ;; *) viol "the replayed record was not restored to broker history under its original id (history: $I3)";; esac
ok "S3: a swept request id is accepted again, but the endpoint's own journal REPLAYS it: no second execution, and the record returns to broker history under its original id"

# S4: where that protection actually lives. The documents warn that deleting an
# endpoint ledger discards deduplication evidence. Sweeping the replayed record
# again and destroying this lab endpoint's journal rehearses the consequence.
kill "$HOST2PID" 2>/dev/null; wait "$HOST2PID" 2>/dev/null
aged2=$(age_records sweep-A) || fail "could not age the replayed scratch record"
[ "$aged2" = 1 ] || viol "expected to age the replayed record once, aged $aged2"
lab_start host3 ./bin/tendril-host -config "$D/host/host.json"; HOST3PID=$LAB_LAST_PID
api_up || fail "api never up after the second restart"
grep -q "retention swept jobs=" "$SCRATCH/host3.log" || viol "the broker did not sweep on the second restart either"
kill -9 "$EP2PID" 2>/dev/null; wait "$EP2PID" 2>/dev/null
[ -d "$D/ep/state/journal" ] || fail "no endpoint journal where the drill expects it: $D/ep/state"
rm -rf "$D/ep/state/journal"
lab_start ep3 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP3PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint without a journal never came back online"
read -r GCODE2 _ <<<"$(api_job "$JA")"
[ "$GCODE2" = 404 ] || viol "the replayed record survived a second sweep (HTTP $GCODE2)"
submit A3 "$(req sweep-A "echo run >> $SIDE; echo a-out" 15000)"
JA3=$(jid "$D/j.A3.json"); [ -n "$JA3" ] || fail "third submission refused: $(head -1 "$D/j.A3.err")"
[ "$JA3" != "$JA" ] || viol "the journal-less endpoint still deduplicated the same request id (id $JA3): the drill's premise is wrong, not the code"
ST=$(wait_terminal "$JA3"); [ "$ST" = succeeded ] || fail "the journal-less retry ended $ST"
[ "$(runs)" = 2 ] || viol "destroying the endpoint journal did not reopen execution (side-effects $(runs), want 2)"
ok "S4: with the endpoint journal gone the same request id DOES execute again: dedup evidence lives in that journal, exactly as the documents warn"

read -r TOT4 CNT4 IDS4 <<<"$(api_jobs)"
[ "$TOT4" = "$CNT4" ] || viol "page total ($TOT4) and counts.total ($CNT4) disagree after two sweeps"
case " $IDS4 " in *" $JA3 "*) : ;; *) viol "the re-executed record is missing from history ($IDS4)";; esac
case " $IDS4 " in *" $JA "*) viol "a twice-swept record is listed again ($IDS4)";; esac
ok "S5: after two sweeps the history page and its global counts still agree, and neither swept record reappears"

# S6: the ordinary path to re-execution, without destroying anything. The
# endpoint prunes its own replay journal: terminal records the broker has
# provably acknowledged, once older than journal_retention_hours. This rehearses
# that aging path (config + an aged record), with the fresh-record control
# proving the window is what removes it, not the configuration alone.
[ -f "$D/ep/endpoint.json" ] || fail "endpoint config missing before the journal-retention phase"
python3 - "$D/ep/endpoint.json" <<'CFG'
import json,sys
p=sys.argv[1]; c=json.load(open(p)); c['journal_retention_hours']=1
json.dump(c,open(p,'w'));
CFG
kill -9 "$EP3PID" 2>/dev/null; wait "$EP3PID" 2>/dev/null
lab_start ep4 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP4PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never came back for the journal-retention phase"
# Journal records are named sha256(job-id).json, not by job id.
JF=$(python3 -c 'import hashlib,sys; print(hashlib.sha256(sys.argv[1].encode()).hexdigest()+".json")' "$JA3")
[ -f "$D/ep/state/journal/$JF" ] || fail "no journal record for the re-executed job $JA3 (expected $D/ep/state/journal/$JF)"
[ "$(ls "$D/ep/state/journal" | wc -l | tr -d ' ')" = 1 ] || viol "expected exactly one journal record at this point, found $(ls "$D/ep/state/journal" | wc -l | tr -d ' ') - the pruning assertions below would be vacuous"
ok "S6a: journal_retention_hours=1 did NOT prune a fresh acknowledged record: the window, not the setting, is what expires it"
python3 - "$D/ep/state/journal/$JF" <<'AGE'
import json,sys
p=sys.argv[1]; j=json.load(open(p)); j['updated']='2020-01-01T00:00:00Z'
json.dump(j,open(p,'w'))
AGE
kill -9 "$EP4PID" 2>/dev/null; wait "$EP4PID" 2>/dev/null
lab_start ep5 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP5PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never came back after journal pruning"
[ -f "$D/ep/state/journal/$JF" ] && viol "the endpoint kept a terminal, acknowledged, aged journal record past journal_retention_hours"
[ "$(ls "$D/ep/state/journal" 2>/dev/null | wc -l | tr -d ' ')" = 0 ] || viol "the journal was not emptied by the prune (left: $(ls "$D/ep/state/journal" 2>/dev/null | tr '\n' ' '))"
ok "S6b: the endpoint pruned its own aged terminal record at startup, exactly as documented"
kill "$HOST3PID" 2>/dev/null; wait "$HOST3PID" 2>/dev/null
aged3=$(age_records sweep-A) || fail "could not age the re-executed scratch record"
[ "$aged3" = 1 ] || viol "expected to age the re-executed record once, aged $aged3"
lab_start host4 ./bin/tendril-host -config "$D/host/host.json"; HOST4PID=$LAB_LAST_PID
api_up || fail "api never up after the third restart"
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "the endpoint never reconnected after the third broker restart"
read -r GCODE3 _ <<<"$(api_job "$JA3")"
[ "$GCODE3" = 404 ] || viol "the broker kept an aged terminal record (HTTP $GCODE3)"
submit A4 "$(req sweep-A "echo run >> $SIDE; echo a-out" 15000)"
JA4=$(jid "$D/j.A4.json"); [ -n "$JA4" ] || fail "resubmission refused: $(head -1 "$D/j.A4.err")"
[ "$JA4" != "$JA3" ] || viol "the aged journal record was replayed as $JA4 instead of expiring"
ST=$(wait_terminal "$JA4"); [ "$ST" = succeeded ] || fail "the aged-path retry ended $ST"
[ "$(runs)" = 3 ] || viol "the aged journal path did not reopen execution (side-effects $(runs), want 3)"
ok "S6c: with both windows passed - no ledger destroyed anywhere - the same request id executed a third time"

# S7: the records the pruning condition protects. A job that dies mid-execution
# stays ambiguous (outcome_unknown) and its endpoint journal record is never
# terminal, so it must never be pruned however old it gets - that record is the
# only evidence that the work was ever accepted. Note the surviving child: an
# endpoint that dies mid-job does not kill the process it started, so the job's
# own output may still land later. The spawn marker, not the output, is what
# proves the device never re-invoked it.
SPAWN="$D/spawn.D"
submit D "$(req sweep-D "echo spawn >> $SPAWN; sleep 30; echo late >> $D/side.D" 60000)"
JD=$(jid "$D/j.D.json"); [ -n "$JD" ] || fail "job D produced no id: $(head -1 "$D/j.D.err")"
DSTATE=""
for i in $(seq 1 40); do DSTATE=$(jstate "$JD"); [ "$DSTATE" = running ] && break; sleep 0.5; done
[ "$DSTATE" = running ] || viol "job D never reached running (state $DSTATE)"
sleep 2
# Kill the device mid-run, then age its journal record WHILE NO ENDPOINT IS
# RUNNING. A live endpoint re-stamps the record as it acknowledges the
# resolution, which makes the pruning claim vacuous - an earlier revision of this
# drill did exactly that and let a mutant that prunes unresolved records pass.
kill -9 "$EP5PID" 2>/dev/null; wait "$EP5PID" 2>/dev/null
JDF=$(python3 -c 'import hashlib,sys; print(hashlib.sha256(sys.argv[1].encode()).hexdigest()+".json")' "$JD")
[ -f "$D/ep/state/journal/$JDF" ] || fail "the journal holds no record of the mid-run job $JD (expected $JDF)"
JSTATE=$(python3 -c "import json,sys; print(json.load(open('$D/ep/state/journal/$JDF'))['state'])")
case "$JSTATE" in succeeded|failed|cancelled|timed_out|expired|outcome_unknown)
  viol "the journal record of a job killed mid-run was already terminal ($JSTATE): S7a would be vacuous"
;; esac
python3 - "$D/ep/state/journal/$JDF" <<'AGE7'
import json,sys
p=sys.argv[1]; j=json.load(open(p)); j['updated']='2020-01-01T00:00:00Z'
json.dump(j,open(p,'w'))
AGE7
# S7a: an unresolved record is never pruned, however old it gets.
lab_start ep6 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP6PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "the endpoint never came back for the unresolved-record phase"
sleep 2
[ -f "$D/ep/state/journal/$JDF" ] || viol "the endpoint pruned the journal record of an UNRESOLVED job: the only evidence that ambiguous work was accepted is gone"
JUPD=$(python3 -c "import json,sys; print(json.load(open('$D/ep/state/journal/$JDF'))['updated'][:4])")
if [ "$JUPD" = 2020 ]; then
  ok "S7a: the aged unresolved record is still on disk with its aged stamp: pruning passed over it, it was not re-delivered"
else
  # Honest limit: the broker re-delivered an outstanding record, so presence
  # alone cannot tell "kept" from "pruned then restored". The pruning guard
  # itself is pinned by TestJournalPruneKeepsUnackedRecentAndNonTerminal.
  ok "S7a: unresolved record present but re-stamped ($JUPD) by broker resync - presence proves nothing here; the guard is unit-pinned, what this phase proves is S7b"
fi
# The broker closes a dangling running job as ambiguous only when a fresh stream
# from the same device attaches, so the endpoint has to be back to settle it.
DSTATE=""
for i in $(seq 1 30); do DSTATE=$(jstate "$JD"); case "$DSTATE" in outcome_unknown|succeeded|failed|timed_out) break;; esac; sleep 1; done
[ "$DSTATE" = outcome_unknown ] || viol "the mid-run device loss settled as $DSTATE instead of staying ambiguous"
NSPAWN=$(grep -c '^spawn$' "$SPAWN" 2>/dev/null)
[ "$NSPAWN" = 1 ] || viol "the mid-run job was invoked $NSPAWN times across the restart: ambiguous work was re-run"
ok "S7b: the job stayed outcome_unknown across the reconnect with exactly one invocation: ambiguous work is never automatically re-run"
# S7c: acknowledgment confirms receipt, not resolution. Even acknowledged unknown
# outcomes must survive age expiry. S6b above proves resolved acknowledged history
# really is pruned, so this assertion distinguishes protection from hoarding.
ACKED7=""
for i in $(seq 1 40); do
  if python3 - "$D/ep/state/journal/$JDF" <<'ACK7'
import json,sys
j=json.load(open(sys.argv[1])); seq=j.get('record_seq',0)
sys.exit(0 if j['state']=='outcome_unknown' and seq>0 and j.get('acked_seq',0)==seq else 1)
ACK7
  then ACKED7=yes; break; fi
  sleep 0.1
done
[ "$ACKED7" = yes ] || fail "S7c: the unknown outcome was not acknowledged before aging"
kill -9 "$EP6PID" 2>/dev/null; wait "$EP6PID" 2>/dev/null
python3 - "$D/ep/state/journal/$JDF" <<'AGE7C'
import json,sys
p=sys.argv[1]; j=json.load(open(p)); j['updated']='2020-01-01T00:00:00Z'
json.dump(j,open(p,'w'))
AGE7C
lab_start ep7 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP7PID=$LAB_LAST_PID
for i in $(seq 1 30); do DEVID=$(dev_id); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "the endpoint never came back after the unknown record was aged"
[ -f "$D/ep/state/journal/$JDF" ] || viol "acknowledgment/age erased an unresolved outcome"
python3 - "$D/ep/state/journal/$JDF" <<'KEEP7' || viol "unknown evidence changed or was recreated during age expiry"
import json,sys
j=json.load(open(sys.argv[1])); seq=j.get('record_seq',0)
assert j['state']=='outcome_unknown' and j['updated']=='2020-01-01T00:00:00Z'
assert seq>0 and j.get('acked_seq',0)==seq
KEEP7
read -r GCODE4 _ <<<"$(api_job "$JD")"
[ "$GCODE4" = 200 ] || viol "the broker lost the ambiguous record (HTTP $GCODE4): the operator has no trace of the unresolved job"
NSPAWN2=$(grep -c '^spawn$' "$SPAWN" 2>/dev/null)
[ "$NSPAWN2" = 1 ] || viol "the unknown job was invoked again after age expiry ($NSPAWN2 invocations)"
ok "S7c: aged acknowledged unknown evidence remains intact, with one invocation; S6 proves resolved history is reclaimed"

# --- S8: full-result compaction preserves outcome receipts -----------------
# Seed only this stopped disposable broker. Its oldest record is queued and
# must survive; settled output can become compact receipts, not forgotten IDs.
kill "$HOST4PID" 2>/dev/null; wait "$HOST4PID" 2>/dev/null
PRE=$(db_query 'SELECT count(*) FROM jobs;')
[ "$PRE" -lt 1000 ] || fail "S8 setup: the store already holds $PRE records - the cap rehearsal needs free room below 1,000 to mean anything"
N=$((1010-PRE))
[ "$N" -ge 20 ] || fail "S8 setup: only $N records can be inserted - the trim assertions need at least 20"
python3 - "$DB" "$N" <<'INS'
import hashlib, sqlite3, sys, datetime
db, n = sys.argv[1], int(sys.argv[2])
con = sqlite3.connect(db)
now = datetime.datetime.now(datetime.timezone.utc)
rows = []
for i in range(1, n + 1):
    upd = now - datetime.timedelta(minutes=i)          # trim-0001 newest ... trim-<n> oldest
    iso = upd.strftime('%Y-%m-%dT%H:%M:%SZ')
    k = 'trim-%04d' % i
    data = ('{"job_id":"%s","digest":"%s","request":{"request_id":"%s","device_id":"synthetic",'
            '"route":"lab","profile":"operator"},"state":"succeeded","record_seq":1,'
            '"created":"%s","updated":"%s","expires":"%s"}') % (k, hashlib.sha1(k.encode()).hexdigest(), k, iso, iso, iso)
    rows.append((k, k, hashlib.sha1(k.encode()).hexdigest(), data))
old = '2020-01-01T00:00:00Z'
data = ('{"job_id":"trim-queued-ancient","digest":"%s","request":{"request_id":"trim-queued-ancient",'
        '"device_id":"synthetic","route":"lab","profile":"operator"},"state":"queued","record_seq":1,'
        '"created":"%s","updated":"%s","expires":"2020-01-02T00:00:00Z"}') % (hashlib.sha1(b'q').hexdigest(), old, old)
rows.append(('trim-queued-ancient', 'trim-queued-ancient', hashlib.sha1(b'q').hexdigest(), data))
con.executemany('INSERT INTO jobs (k,request_id,digest,data) VALUES (?,?,?,?)', rows)
con.commit()
print(con.execute('SELECT count(*) FROM jobs').fetchone()[0])
INS
TOT=$(db_query 'SELECT count(*) FROM jobs;')
[ "$TOT" -gt 1000 ] || fail "S8 fixture is vacuous: the store holds $TOT records, not more than the 1,000 cap"
ok "S8a: store filled to $TOT records ($PRE real + $N synthetic terminal + 1 ancient queued), above the cap"
lab_start host5 ./bin/tendril-host -config "$D/host/host.json"; HOST5PID=$LAB_LAST_PID
api_up || fail "S8: the restarted broker did not answer"
SWEPT=$(grep -o 'retention swept jobs=[0-9]*' "$SCRATCH/host5.log" 2>/dev/null | tail -1 | cut -d= -f2)
[ -n "$SWEPT" ] || fail "S8: the restarted broker never reported a retention sweep, so the cap was not applied at startup"
[ "$SWEPT" = "$((TOT-1000))" ] || viol "the sweep reclaimed $SWEPT full records, want $((TOT-1000)) to reach the cap"
POST=$(db_query 'SELECT count(*) FROM jobs;')
[ "$POST" = "1000" ] || viol "the store holds $POST records after the sweep, want exactly the 1,000 cap"
GONE=$(db_query "SELECT count(*) FROM jobs WHERE k >= 'trim-$(printf '%04d' "$((N-9))")' AND k <= 'trim-$(printf '%04d' "$N")';")
[ "$GONE" = "0" ] || viol "$GONE of the 10 oldest synthetic terminal records survived the trim"
KEPT=$(db_query "SELECT count(*) FROM jobs WHERE k >= 'trim-0001' AND k <= 'trim-0010';")
[ "$KEPT" = "10" ] || viol "only $KEPT of the 10 newest synthetic terminal records survived - the trim is not removing the oldest"
[ "$(db_query "SELECT count(*) FROM jobs WHERE k='trim-queued-ancient';")" = "1" ] || viol "the cap evicted an unresolved (queued) record - the bound is not allowed to cost the operator outstanding work"
read -r VTOT VCNT _ <<<"$(api_jobs)"
[ "$VTOT" = "$TOT" ] || viol "history lost compact receipts: total=$VTOT want $TOT"
[ "$(db_query 'SELECT count(*) FROM job_receipts;')" = "$SWEPT" ] || viol "full results were removed without receipts"
read -r QCODE _ <<<"$(api_job trim-queued-ancient)"
[ "$QCODE" = "200" ] || viol "the ancient queued record is gone from the operator's view (HTTP $QCODE)"
ok "S8b: the sweep removed exactly $SWEPT records to reach the cap - the 10 oldest terminal ones became receipts, the 10 newest stayed, and the store's oldest record overall (queued, 2020) is still readable at HTTP 200"

# --- S9: a full completed history still executes new commands exactly once --
CNT8=$(db_query 'SELECT count(*) FROM jobs;')
SZ8=$(db_query 'SELECT coalesce(sum(length(data)),0) FROM jobs;')
[ "$CNT8" = "1000" ] || fail "S9 setup: S8 left the store at $CNT8 records, not at the 1,000 cap"
DEVOK=""
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && { DEVOK=yes; break; }; sleep 0.5; done
[ -n "$DEVOK" ] || fail "S9 setup: the lab endpoint never reconnected after the S8 broker restart - a refusal could then be blamed on the device rather than the store"
[ -n "$(dev_id)" ] || fail "S9 setup: the lab endpoint is not online, so a refusal could be blamed on the device"
submit s9-full "$(req s9-full "echo once >> $D/capacity-counter; echo ready" 5000)"
J9=$(jid "$D/j.s9-full.json")
[ -n "$J9" ] && [ "$(wait_terminal "$J9")" = succeeded ] || fail "S9a: full completed history blocked execution"
[ "$(wc -l < "$D/capacity-counter" | tr -d ' ')" = 1 ] || fail "S9a: expected one invocation"
[ "$(db_query 'SELECT count(*) FROM jobs;')" = 1000 ] || fail "S9a: admission raised the full-result cap"
kill "$HOST5PID" 2>/dev/null; wait "$HOST5PID" 2>/dev/null
# Put the real command first in the pressure queue without expiring its receipt.
python3 - "$DB" "$J9" <<'OLDREAL'
import sqlite3,sys,datetime
with sqlite3.connect(sys.argv[1]) as con:
    stamp=(datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(days=2)).isoformat().replace('+00:00','Z')
    con.execute("UPDATE jobs SET data=json_set(data,'$.updated',?) WHERE k=?",(stamp,sys.argv[2]))
OLDREAL
lab_start host5b ./bin/tendril-host -config "$D/host/host.json"; HOST5PID=$LAB_LAST_PID
api_up || fail "S9a: broker restart failed"
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && break; sleep 0.5; done
submit s9-next "$(req s9-next "echo next" 5000)"
J9NEXT=$(jid "$D/j.s9-next.json")
[ -n "$J9NEXT" ] && [ "$(wait_terminal "$J9NEXT")" = succeeded ] || fail "S9a: next command failed"
./bin/tendril job -config "$CFG" -id "$J9" > "$D/receipt9.json" || fail "S9a: old job disappeared"
python3 - "$D/receipt9.json" "$J9" <<'RECEIPT9' || fail "S9a: receipt did not retain identity/outcome"
import json,sys
j=json.load(open(sys.argv[1])); assert j['job_id']==sys.argv[2] and j['state']=='succeeded' and j['history_pruned'] and j['result']['truncated']
assert 'RESULT_PRUNED' in j['result']['error']
RECEIPT9
kill "$HOST5PID" 2>/dev/null; wait "$HOST5PID" 2>/dev/null
lab_start host5c ./bin/tendril-host -config "$D/host/host.json"; HOST5PID=$LAB_LAST_PID
api_up || fail "S9a: receipt restart failed"
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && break; sleep 0.5; done
[ -n "$(dev_id)" ] || fail "S9a: endpoint could not reconcile compact receipts"
submit s9-retry "$(cat "$D/req.s9-full.json")"
[ "$(jid "$D/j.s9-retry.json")" = "$J9" ] || fail "S9a: retry changed job ID"
[ "$(wc -l < "$D/capacity-counter" | tr -d ' ')" = 1 ] || fail "S9a: retry executed the command again"
ok "S9a: command ran at the unchanged cap; after compaction and restart its retry returned the same outcome with one invocation"
kill "$HOST5PID" 2>/dev/null; wait "$HOST5PID" 2>/dev/null
db_query "DELETE FROM jobs WHERE k<>'$JD';" || fail "could not clear resolved scratch history"
db_query 'DELETE FROM job_receipts;' || fail "could not clear scratch receipts"
db_query 'DELETE FROM job_aliases;' || fail "could not clear scratch aliases"
python3 - "$DB" <<'INS2'
import hashlib, sqlite3, sys, datetime
db = sys.argv[1]
con = sqlite3.connect(db)
now = datetime.datetime.now(datetime.timezone.utc)
iso = now.strftime('%Y-%m-%dT%H:%M:%SZ')
exp = (now + datetime.timedelta(days=7)).strftime('%Y-%m-%dT%H:%M:%SZ')
rows = []
for i in range(1, 1007):                      # 1,006 outstanding records, none of them finished
    k = 'live-%04d' % i
    data = ('{"job_id":"%s","digest":"%s","request":{"request_id":"%s","device_id":"synthetic",'
            '"route":"lab","profile":"operator"},"state":"queued","record_seq":1,'
            '"created":"%s","updated":"%s","expires":"%s"}') % (k, hashlib.sha1(k.encode()).hexdigest(), k, iso, iso, exp)
    rows.append((k, k, hashlib.sha1(k.encode()).hexdigest(), data))
for i in range(1, 5):                          # only four finished records in the whole store
    k = 'done-%04d' % i
    data = ('{"job_id":"%s","digest":"%s","request":{"request_id":"%s","device_id":"synthetic",'
            '"route":"lab","profile":"operator"},"state":"succeeded","record_seq":1,'
            '"created":"%s","updated":"%s","expires":"%s"}') % (k, hashlib.sha1(k.encode()).hexdigest(), k, iso, iso, iso)
    rows.append((k, k, hashlib.sha1(k.encode()).hexdigest(), data))
con.executemany('INSERT INTO jobs (k,request_id,digest,data) VALUES (?,?,?,?)', rows)
con.commit()
INS2
TOT9=$(db_query 'SELECT count(*) FROM jobs;')
FIN9=$(db_query "SELECT count(*) FROM jobs WHERE json_extract(data,'\$.state') IN ('succeeded','failed','cancelled','timed_out','expired');")
[ "$TOT9" = "1011" ] && [ "$FIN9" = "4" ] || fail "S9b fixture is wrong: $TOT9 records of which $FIN9 are resolved; the protected S7 outcome must also remain"
ok "S9b setup: 1,011 records, only $FIN9 resolved; the S7 unknown outcome remains protected"
lab_start host6 ./bin/tendril-host -config "$D/host/host.json"; HOST6PID=$LAB_LAST_PID
api_up || fail "S9b: the restarted broker did not answer"
SWEPT9=$(grep -o 'retention swept jobs=[0-9]*' "$SCRATCH/host6.log" 2>/dev/null | tail -1 | cut -d= -f2)
[ "$SWEPT9" = "4" ] || viol "the sweep deleted ${SWEPT9:-nothing} in the exhaustion case, want all 4 terminal records and not one more"
# Settle replay before comparing normal-admission and recovered-history pools.
DEVOK2=""
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && { DEVOK2=yes; break; }; sleep 0.5; done
[ -n "$DEVOK2" ] || fail "S9d setup: endpoint replay did not complete"
POST9=$(db_query "SELECT count(*) FROM jobs WHERE coalesce(json_extract(data,'\$.dispatch_state'),'')<>'recovered';")
[ "$POST9" = "1007" ] || viol "the store holds $POST9 records after the sweep, want 1,007 including the protected S7 outcome"
[ "$(db_query "SELECT count(*) FROM jobs WHERE coalesce(json_extract(data,'\$.dispatch_state'),'')<>'recovered' AND json_extract(data,'\$.state') IN ('succeeded','failed','cancelled','timed_out','expired');")" = "0" ] || viol "a resolved full record survived the exhaustion sweep"
[ "$(db_query "SELECT count(*) FROM jobs WHERE k='$JD' AND json_extract(data,'\$.state')='outcome_unknown';")" = "1" ] || viol "capacity pressure erased the S7 unknown outcome"
read -r VTOT9 _ <<<"$(api_jobs)"
REC9=$(db_query "SELECT count(*) FROM job_history WHERE json_extract(data,'\$.dispatch_state')='recovered';")
[ "$VTOT9" = "$((1011+REC9))" ] || viol "history total=$VTOT9 lost protected work, receipts or recovered observations"
ok "S9c: four resolved results compacted; 1,006 outstanding records and the S7 unknown outcome remain above the nominal cap"
submit s9-over "$(req s9-over "echo never-run" 5000)"
ERR9B=$(cat "$D/j.s9-over.err" 2>/dev/null)
printf '%s' "$ERR9B" | grep -q "RESOURCE_LIMIT: broker protected job count" || fail "S9d: a submission into an over-cap store was not refused (got: ${ERR9B:-no error})"
ok "S9d: protected work alone exceeds the cap; admission refuses with the protected-count reason"
# --- S10: protected bytes, then completed bytes, below the count limit -------
kill "$HOST6PID" 2>/dev/null; wait "$HOST6PID" 2>/dev/null
db_query "DELETE FROM jobs WHERE k<>'$JD';" || fail "could not clear resolved scratch history"
db_query 'DELETE FROM job_receipts;' || fail "could not clear scratch receipts"
db_query 'DELETE FROM job_aliases;' || fail "could not clear scratch aliases"
python3 - "$DB" <<'INS3'
import hashlib, json, sqlite3, sys, datetime
db = sys.argv[1]
con = sqlite3.connect(db)
now = datetime.datetime.now(datetime.timezone.utc)
iso = now.strftime('%Y-%m-%dT%H:%M:%SZ')
pad = 'x' * (2 * 1024 * 1024)
rows = []
for i in range(1, 67):                        # 66 unresolved records, ~2 MiB each
    k = 'big-%04d' % i
    data = json.dumps({'job_id': k, 'digest': hashlib.sha1(k.encode()).hexdigest(),
        'request': {'request_id': k, 'device_id': 'synthetic', 'route': 'lab', 'profile': 'operator'},
        'state': 'outcome_unknown', 'record_seq': 1, 'created': iso, 'updated': iso, 'expires': iso,
        'pad': pad})
    rows.append((k, k, hashlib.sha1(k.encode()).hexdigest(), data))
con.executemany('INSERT INTO jobs (k,request_id,digest,data) VALUES (?,?,?,?)', rows)
con.commit()
INS3
BIGC=$(db_query 'SELECT count(*) FROM jobs;')
BIGSZ=$(db_query 'SELECT coalesce(sum(length(data)),0) FROM jobs;')
[ "$BIGC" -lt 1000 ] || fail "S10 fixture is wrong: $BIGC records - the count term must not be what refuses here"
[ "$BIGSZ" -ge $((128*1024*1024)) ] || fail "S10 fixture is wrong: only $BIGSZ bytes - the 128 MiB budget needs to be reached"
ok "S10a: store holds $BIGC records but $BIGSZ bytes - above the 128 MiB logical budget and far below the 1,000-record bound"
lab_start host7 ./bin/tendril-host -config "$D/host/host.json"; HOST7PID=$LAB_LAST_PID
api_up || fail "S10: the restarted broker did not answer"
[ "$(db_query "SELECT count(*) FROM jobs WHERE coalesce(json_extract(data,'\$.dispatch_state'),'')<>'recovered';")" = "$BIGC" ] || viol "the startup sweep changed the normal pool in the budget case - unresolved records must stay protected"
DEVOK3=""
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && { DEVOK3=yes; break; }; sleep 0.5; done
[ -n "$DEVOK3" ] || fail "S10 setup: the endpoint never reconnected after the restart - a refusal could then be blamed on the device"
submit s10-big "$(req s10-big "echo never-run" 5000)"
ERR10=$(cat "$D/j.s10-big.err" 2>/dev/null)
printf '%s' "$ERR10" | grep -q "RESOURCE_LIMIT: broker protected job bytes" || fail "S10b: protected byte budget did not refuse (got: ${ERR10:-no error})"
ok "S10b: protected bytes refuse independently of record count, with a distinct reason"
kill "$HOST7PID" 2>/dev/null; wait "$HOST7PID" 2>/dev/null
# Fixture-only state transition: real unknown effects require reconciliation.
db_query "UPDATE jobs SET data=json_set(data,'\$.state','succeeded') WHERE k LIKE 'big-%';"
lab_start host8 ./bin/tendril-host -config "$D/host/host.json"; HOST8PID=$LAB_LAST_PID
api_up || fail "S10c: restart failed"
for i in $(seq 1 40); do [ -n "$(dev_id)" ] && break; sleep 0.5; done
submit s10-reclaimed "$(req s10-reclaimed "echo reclaimed" 5000)"
J10=$(jid "$D/j.s10-reclaimed.json")
[ -n "$J10" ] && [ "$(wait_terminal "$J10")" = succeeded ] || fail "S10c: completed byte pressure still blocked work"
./bin/tendril jobs -config "$CFG" -capacity > "$D/capacity10.json" || fail "S10c: capacity unavailable"
python3 - "$D/capacity10.json" <<'CAP10' || fail "S10c: storage bounds changed or exceeded"
import json,sys
c=json.load(open(sys.argv[1])); assert c['record_limit']==1000 and c['byte_limit']==128*1024*1024 and c['receipts']>0
assert c['full_bytes']+c['pending']*c['pending_reserve_bytes'] < c['byte_limit']
CAP10
ok "S10c: completed bytes reclaimed into receipts; command executed within unchanged bounds"

lab_cleanup
echo "RETENTION-SWEEP-DRILL: age expiry, pressure compaction, durable request receipts, single-execution retry after restart, protected-work refusal and unchanged byte/count bounds verified"
