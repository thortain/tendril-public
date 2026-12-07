#!/usr/bin/env bash
# Job-history drill (#6 CLI/agent surface, #7 durable history, #129 attention
# aggregate). Runs live components and drives them only through the CLI, then
# checks the page against the broker's own counts:
#   L1 the history page carries global counts matching the retained mix;
#   L2 -job-state attention selects EXACTLY the jobs counted by counts.attention
#      and never a succeeded one (the #129 defect class: a shortcut whose list
#      and card disagree);
#   L3 the raw API reports the same attention total as the CLI, so the CLI is a
#      transport and not a second filter implementation;
#   L4 pagination and device scoping leave the global counts alone;
#   L5 a near-miss aggregate spelling is refused with the broker's own token;
#   L6 the active aggregate excludes settled work.
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-jobs-history-drill || exit 1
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
mkdir -p "$D/ep"
cd "$T" || exit 1
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
viol(){ echo "DRILL-FAIL (invariant, not timing): $1"; exit 1; }
CFG="$D/client.json"
jstate(){ ./bin/tendril job -config "$CFG" -id "$1" -wait 1s 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin).get('state',''))" 2>/dev/null; }
wait_terminal(){ local s=""; for i in $(seq 1 30); do s=$(jstate "$1"); case "$s" in succeeded|failed|cancelled|timed_out|expired|outcome_unknown) break;; esac; sleep 1; done; printf '%s' "$s"; }
api_up(){ for i in $(seq 1 40); do ./bin/tendril devices -config "$CFG" >/dev/null 2>&1 && return 0; sleep 0.25; done; return 1; }
submit(){ local tag=$1 body=$2; printf '%s' "$body" > "$D/req.$tag.json"; ./bin/tendril submit -config "$CFG" -file "$D/req.$tag.json" -wait 100ms > "$D/j.$tag.json" 2>"$D/j.$tag.err"; }
jid(){ python3 -c "import json,sys; print(json.load(open('$1')).get('job_id',''))" 2>/dev/null; }
# jobs <flags> -> prints the decoded JobList envelope on stdout
hist(){ ./bin/tendril jobs -config "$CFG" "$@" 2>"$D/hist.err"; }
hist_states(){ python3 -c "import json,sys; d=json.load(sys.stdin); print(' '.join(sorted(x['state'] for x in d['jobs'])))"; }
hist_ids(){ python3 -c "import json,sys; d=json.load(sys.stdin); print(' '.join(sorted(x['job_id'] for x in d['jobs'])))"; }

go build -o bin/ ./cmd/... || fail "build"
./bin/tendril init -out "$CFG" -state "$D/host" -listen "$LISTEN_IP:$LISTEN_PORT" -api "127.0.0.1:$API_PORT" -server-name tendril.test -allow-cidr "$CIDR" >/dev/null || fail init
lab_start host ./bin/tendril-host -config "$D/host/host.json"; HOSTPID=$LAB_LAST_PID
api_up || fail "api never up"
printf '{"name":"hist-lab","route":"lab","profile":"operator","capabilities":["exec"]}' > "$D/spec.json"
./bin/tendril enroll -config "$CFG" -file "$D/spec.json" -out "$D/ticket.json" >/dev/null || fail enroll
python3 - "$D" <<'PY'
import json,sys,os
d=sys.argv[1]; t=json.load(open(os.path.join(d,'ticket.json')))
open(os.path.join(d,'ep','token.txt'),'w').write(t['token']); os.chmod(os.path.join(d,'ep','token.txt'),0o600)
PY
cat > "$D/ep/endpoint.json" <<EOF
{"broker":"$LISTEN_IP:$LISTEN_PORT","server_name":"tendril.test","name":"hist-lab","route":"lab","profile":"operator","ca_file":"$D/host/ca.pem","cert_file":"$D/ep/cert.pem","key_file":"$D/ep/key.pem","token_file":"$D/ep/token.txt","state_dir":"$D/ep/state"}
EOF
lab_start ep ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EPPID=$LAB_LAST_PID
DEVID=""
for i in $(seq 1 30); do DEVID=$(./bin/tendril devices -config "$CFG" 2>/dev/null | python3 -c "import json,sys; ds=json.load(sys.stdin); print(next((x['device_id'] for x in ds if x.get('name')=='hist-lab' and x.get('online')),''))"); [ -n "$DEVID" ] && break; sleep 1; done
[ -n "$DEVID" ] || fail "endpoint never appeared online"

req(){ printf '{"request_id":"%s","device_id":"%s","route":"lab","profile":"operator","operation":"exec","executable":"%s","args":["-c","%s"],"timeout_ms":%s}' "$1" "$DEVID" "$2" "$3" "$4"; }
submit ok "$(req hist-ok /bin/sh 'exit 0' 5000)"
JSOK=$(jid "$D/j.ok.json"); [ -n "$JSOK" ] || fail "succeeded job id missing: $(head -1 "$D/j.ok.err")"
submit bad "$(req hist-bad /bin/sh 'exit 3' 5000)"
JSBAD=$(jid "$D/j.bad.json"); [ -n "$JSBAD" ] || fail "failing job id missing"
submit slow "$(req hist-slow /bin/sh 'sleep 5' 1000)"
JSTO=$(jid "$D/j.slow.json"); [ -n "$JSTO" ] || fail "timing-out job id missing"
submit long "$(req hist-long /bin/sh 'sleep 8' 20000)"
JSCN=$(jid "$D/j.long.json"); [ -n "$JSCN" ] || fail "cancellable job id missing"

ST=$(wait_terminal "$JSOK"); [ "$ST" = succeeded ] || fail "baseline succeeded job ended $ST"
ST=$(wait_terminal "$JSBAD"); [ "$ST" = failed ] || fail "deliberate nonzero exit ended $ST (want failed)"
ST=$(wait_terminal "$JSTO"); [ "$ST" = timed_out ] || fail "short timeout over a longer run ended $ST (want timed_out)"
sleep 1
./bin/tendril cancel -config "$CFG" -id "$JSCN" >/dev/null 2>&1 || fail "cancel request refused"
ST=$(wait_terminal "$JSCN"); [ "$ST" = cancelled ] || fail "cancelled job ended $ST (want cancelled)"

# Expired outcome: the endpoint must be gone so the work queues, and the TTL
# then closes it without execution.
kill -9 "$EPPID" 2>/dev/null; wait "$EPPID" 2>/dev/null
sleep 1
printf '{"request_id":"hist-expire","device_id":"%s","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","true"],"timeout_ms":5000,"queue_if_offline":true,"queue_ttl_ms":1500}' "$DEVID" > "$D/req.exp.json"
./bin/tendril submit -config "$CFG" -file "$D/req.exp.json" -wait 100ms > "$D/j.exp.json" 2>"$D/j.exp.err" || fail "queued submit while offline refused: $(head -1 "$D/j.exp.err")"
JSEX=$(jid "$D/j.exp.json"); [ -n "$JSEX" ] || fail "expired-job id missing"
# Expiry is closed by the endpoint's durable ledger when the queued work is
# redelivered, not by a broker timer: work whose device never returns stays
# queued by design. Waiting past the deadline first, then reconnecting, removes
# any race between the TTL and the reconnect.
sleep 2.5
lab_start ep2 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"; EP2PID=$LAB_LAST_PID
ST=$(wait_terminal "$JSEX"); [ "$ST" = expired ] || fail "queued work past its TTL ended $ST (want expired)"

# L1: the page plus global counts over a mix that is provably mixed.
PAGE=$(hist)
[ -n "$PAGE" ] || fail "jobs listing produced nothing: $(head -1 "$D/hist.err")"
TOTAL=$(printf '%s' "$PAGE" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")
NATT=$(printf '%s' "$PAGE" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['attention'])")
NTOT=$(printf '%s' "$PAGE" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])")
[ "$NTOT" = 5 ] || viol "global counts.total=$NTOT for five retained jobs"
[ "$TOTAL" = 5 ] || viol "unfiltered page total=$TOTAL while five jobs are retained"
STATES=$(printf '%s' "$PAGE" | hist_states)
case "$STATES" in *succeeded*) : ;; *) viol "fixture lost its succeeded job; attention assertions would be vacuous";; esac
case "$STATES" in *failed*) : ;; *) viol "fixture lost its failed job";; esac
ok "history page carries five retained jobs with global counts and a mixed outcome set ($STATES)"

# L2: the attention aggregate is exactly what the counts advertise, and a
# succeeded job never rides along (that is #129's defect class).
ATT=$(hist -job-state attention)
ATTOTAL=$(printf '%s' "$ATT" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")
[ "$ATTOTAL" = "$NATT" ] || viol "attention page total $ATTOTAL but counts.attention $NATT: card and list disagree"
AIDS=$(printf '%s' "$ATT" | hist_ids)
ASTATES=$(printf '%s' "$ATT" | hist_states)
case "$AIDS" in *"$JSOK"*) viol "attention page included the succeeded job $JSOK";; esac
case "$ASTATES" in *succeeded*) viol "attention aggregate leaked a succeeded row";; esac
for want in "$JSBAD" "$JSTO" "$JSCN" "$JSEX"; do case "$AIDS" in *"$want"*) : ;; *) viol "attention page omitted $want";; esac; done
[ "$ATTOTAL" = 4 ] || viol "attention page returned $ATTOTAL rows for four attention outcomes of five retained jobs"
ok "attention page == counts.attention ($ATTOTAL rows: $ASTATES), succeeded job excluded"

# L3: the raw API says the same thing, so the CLI is not filtering locally.
api_total(){ python3 - "$CFG" "$API_PORT" "$1" <<'APIPY'
import json,ssl,sys,urllib.request
cfg,port,state=sys.argv[1],sys.argv[2],sys.argv[3]
c=json.load(open(cfg))
tok=open(c['token_file']).read().strip()
ctx=ssl.create_default_context(cafile=c['ca_file'])
req=urllib.request.Request('https://127.0.0.1:%s/v1/jobs?state=%s'%(port,state), headers={'Authorization':'Bearer '+tok,'Host':'tendril.test'})
with urllib.request.urlopen(req,context=ctx,timeout=5) as r:
    print(json.load(r)['total'])
APIPY
}
APIATT=$(api_total attention 2>/dev/null)
[ "$APIATT" = "$ATTOTAL" ] || fail "raw API attention total $APIATT differs from CLI page total $ATTOTAL"
ok "CLI attention page and raw API agree ($APIATT rows)"

# L4: pagination and scoping must not bend the global counts.
ONE=$(hist -limit 1)
ONEROWS=$(printf '%s' "$ONE" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['jobs']))")
ONETOTAL=$(printf '%s' "$ONE" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")
ONECOUNT=$(printf '%s' "$ONE" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])")
[ "$ONEROWS" = 1 ] || fail "-limit 1 returned $ONEROWS rows"
[ "$ONETOTAL" = 5 ] && [ "$ONECOUNT" = 5 ] || viol "pagination changed totals ($ONETOTAL/$ONECOUNT)"
SCOPED=$(hist -device "$DEVID")
[ "$(printf '%s' "$SCOPED" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")" = 5 ] || fail "device-scoped history lost rows"
NONE=$(hist -device "no-such-device" -job-state attention)
NONE_T=$(printf '%s' "$NONE" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
NONE_C=$(printf '%s' "$NONE" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])" 2>/dev/null)
[ "$NONE_T" = 0 ] || fail "unknown device still matched $NONE_T rows"
[ "$NONE_C" = 5 ] || viol "filtering rewrote the global counts ($NONE_C)"
ok "one-row page and unknown-device page leave global counts at 5"
# Filtering must happen before paging, not after it: one row of the attention
# aggregate still reports that aggregate's own total. A client-side filter
# applied to an already-paged response cannot produce this pair.
ONEATT=$(hist -job-state attention -limit 1)
OA_ROWS=$(printf '%s' "$ONEATT" | python3 -c "import json,sys; print(len(json.load(sys.stdin)['jobs']))")
OA_TOTAL=$(printf '%s' "$ONEATT" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")
OA_STATE=$(printf '%s' "$ONEATT" | python3 -c "import json,sys; print(json.load(sys.stdin)['jobs'][0]['state'])")
[ "$OA_ROWS" = 1 ] || fail "attention page with -limit 1 returned $OA_ROWS rows"
[ "$OA_TOTAL" = 4 ] || viol "state filter applied after paging: total $OA_TOTAL, want the aggregate's own 4"
case " failed cancelled timed_out expired " in *" $OA_STATE "*) : ;; *) viol "paged attention row carries state $OA_STATE";; esac
ok "aggregate filter composes with paging (1 row of 4, state $OA_STATE)"

# L5: near-miss spellings keep refusing with the broker's token, so a typo
# cannot silently select nothing.
ERR=$(hist -job-state attantion)
[ -n "$ERR" ] && viol "near-miss state was accepted: $(printf '%s' "$ERR" | head -c 80)"
grep -q "unknown job state" "$D/hist.err" || fail "near-miss refusal lost its token: $(head -1 "$D/hist.err")"
grep -q "400" "$D/hist.err" || fail "near-miss refusal not a 400: $(head -1 "$D/hist.err")"
ok "near-miss state refused with broker 400 unknown job state"

# L6: the active aggregate excludes settled work.
ACT=$(hist -job-state active)
ACTT=$(printf '%s' "$ACT" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])")
[ "$ACTT" = 0 ] || fail "active aggregate matched $ACTT settled jobs"
ok "active aggregate excludes settled work"


# L7: recovery through the caller's own request id - the job id is not needed.
OKID=$(jid "$D/j.ok.json"); [ -n "$OKID" ] || fail "succeeded job id missing; recovery check would be vacuous"
RHP=$(hist -request-id hist-ok)
RHT=$(printf '%s' "$RHP" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
RHID=$(printf '%s' "$RHP" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['jobs'][0]['job_id'] if d['total']==1 else '')" 2>/dev/null)
RHC=$(printf '%s' "$RHP" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])" 2>/dev/null)
[ "$RHT" = 1 ] || viol "request-id lookup returned $RHT rows for a request id the schema keeps unique"
[ "$RHID" = "$OKID" ] || viol "request-id lookup resolved $RHID, but the submit returned $OKID"
[ "$RHC" = 5 ] || viol "request-id filter rewrote the global counts ($RHC)"
ok "request-id lookup resolves exactly the record the submit returned, counts intact"

./bin/tendril job -config "$CFG" -request-id hist-ok -wait 1s > "$D/byreq.json" 2>"$D/byreq.err" || fail "job -request-id refused: $(head -1 "$D/byreq.err")"
[ "$(jid "$D/byreq.json")" = "$OKID" ] || fail "job -request-id resolved a different record: $(jid "$D/byreq.json") vs $OKID"
ok "single-record recovery by request id reaches the same job"

./bin/tendril job -config "$CFG" -request-id hist-never-submitted -wait 1s > "$D/miss.out" 2>"$D/miss.err"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/miss.out"; fail "unknown request id reported success"; }
grep -qi "never submitted" "$D/miss.err" "$D/miss.out" 2>/dev/null || fail "miss lost the first explanation: $(head -1 "$D/miss.err")"
grep -qi "retention" "$D/miss.err" "$D/miss.out" 2>/dev/null || fail "miss lost the retention explanation: $(head -1 "$D/miss.err")"
if [ -s "$D/miss.out" ]; then fail "a refused lookup printed a record anyway: $(head -c 120 "$D/miss.out")"; fi
ok "unknown request id refuses, naming both explanations and printing nothing"

hist -requestid hist-ok > "$D/typo.json" 2>"$D/typo.err"; rc=$?
[ "$rc" -ne 0 ] || fail "a typoed filter spelling was accepted at the CLI"
ok "typoed filter spelling refuses at the CLI instead of returning an empty page"


# L8: a cancellation nobody has confirmed yet is countable and selectable.
# The endpoint is put away first, so nothing can settle the queued work: the
# aggregate then states a fact about stored state, not a race window.
kill -9 "$EP2PID" 2>/dev/null; wait "$EP2PID" 2>/dev/null
sleep 1
printf '{"request_id":"hist-cancel-pending","device_id":"%s","route":"lab","profile":"operator","operation":"exec","executable":"/bin/sh","args":["-c","sleep 20"],"timeout_ms":30000,"queue_if_offline":true,"queue_ttl_ms":900000}' "$DEVID" > "$D/req.can.json"
./bin/tendril submit -config "$CFG" -file "$D/req.can.json" -wait 100ms > "$D/j.can.json" 2>"$D/j.can.err" || fail "queued submit while offline refused: $(head -1 "$D/j.can.err")"
JSCAN=$(jid "$D/j.can.json"); [ -n "$JSCAN" ] || fail "queued cancellable job id missing"
./bin/tendril cancel -config "$CFG" -id "$JSCAN" > "$D/can.req" 2>"$D/can.err" || fail "cancel request refused: $(head -1 "$D/can.err")"
CAN=$(hist -job-state cancelling)
[ -n "$CAN" ] || fail "cancelling listing produced nothing: $(head -1 "$D/hist.err")"
CANT=$(printf '%s' "$CAN" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
CANC=$(printf '%s' "$CAN" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['cancelling'])" 2>/dev/null)
CANID=$(printf '%s' "$CAN" | python3 -c "import json,sys; d=json.load(sys.stdin); print(d['jobs'][0]['job_id'] if d['total']==1 else '')" 2>/dev/null)
CANST=$(printf '%s' "$CAN" | python3 -c "import json,sys; print(json.load(sys.stdin)['jobs'][0]['state'])" 2>/dev/null)
[ "$CANT" = 1 ] || viol "outstanding-cancellation page held $CANT rows"
[ "$CANT" = "$CANC" ] || viol "cancelling page $CANT disagrees with counts.cancelling $CANC"
[ "$CANID" = "$JSCAN" ] || viol "cancelling page resolved $CANID instead of the requested job $JSCAN"
[ "$CANST" = queued ] || viol "an unconfirmed cancellation was recorded as state $CANST"
ok "outstanding cancellation: page == counts.cancelling (1), still queued, no fabricated outcome"

# Reconnect: the endpoint's ledger receives the work together with the request on
# record, settles it, and the aggregate must drain. This half is timing-tolerant.
lab_start ep3 ./bin/tendril-endpoint -config "$D/ep/endpoint.json"
C=""
for i in $(seq 1 40); do
  C=$(hist -job-state cancelling | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['cancelling'])" 2>/dev/null)
  [ "$C" = 0 ] && break
  sleep 0.5
done
[ "$C" = 0 ] || viol "cancelling aggregate never drained after the endpoint returned (still $C)"
ST=$(wait_terminal "$JSCAN")
[ "$ST" = cancelled ] || fail "queued work with a cancel on record ended $ST after redelivery (want cancelled)"
ok "cancelling aggregate drains once the endpoint reports the outcome"

# The list view carries the endpoint's own statement about how a process ended,
# so "settled" and "settled with a termination observation" differ without
# fetching each full record.
TERMTO=$(hist -job-state attention | python3 -c "
import json,sys
d=json.load(sys.stdin)
print(next((j.get('termination','') for j in d['jobs'] if j['job_id']=='$JSTO'),''))" 2>/dev/null)
[ -n "$TERMTO" ] || viol "the timed_out row surfaced no termination observation"
[ "${#TERMTO}" -le 512 ] || viol "termination observation exceeded the projection bound (${#TERMTO})"
ok "list view carries the endpoint's termination statement: $TERMTO"

# L9: a created-time window, inclusive at whole seconds. The bounds are computed
# around the run so the covering window is not a guess about the clock, and the
# far-past/far-future windows are deterministic empty answers.
WINEND=$(python3 -c "import datetime;print((datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(minutes=10)).strftime('%Y-%m-%dT%H:%M:%SZ'))")
WINSTART=$(python3 -c "import datetime;print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(minutes=10)).strftime('%Y-%m-%dT%H:%M:%SZ'))")
# The expected row count is read from the store at this moment, not written as a
# literal: earlier windows in this drill add jobs, and a hard-coded 5 went stale
# the moment the cancelling window added one (it failed as "held 6 rows, want all
# 5"). The bound below still refuses a vacuous cover.
WINALL=$(hist | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])" 2>/dev/null)
[ -n "$WINALL" ] || fail "unfiltered total unavailable; the covering window would be unanchored"
WIN=$(hist -since "$WINSTART" -until "$WINEND")
WINT=$(printf '%s' "$WIN" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
WINC=$(printf '%s' "$WIN" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])" 2>/dev/null)
[ "$WINT" = "$WINALL" ] || viol "a window covering the run held $WINT rows while the store retains $WINALL"
[ "$WINC" = "$WINALL" ] || viol "time window rewrote the global counts ($WINC vs $WINALL)"
[ "$WINT" -ge 5 ] || viol "the covering window is vacuous: only $WINT rows to cover"
ok "window covering the run returns every retained job ($WINT) with global counts intact"

PAST=$(hist -since "2000-01-01T00:00:00Z" -until "2000-01-01T00:00:01Z")
PASTT=$(printf '%s' "$PAST" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
PASTC=$(printf '%s' "$PAST" | python3 -c "import json,sys; print(json.load(sys.stdin)['counts']['total'])" 2>/dev/null)
[ "$PASTT" = 0 ] || viol "far-past window returned $PASTT rows"
[ "$PASTC" = "$WINALL" ] || viol "empty window rewrote the global counts ($PASTC vs $WINALL)"
FUT=$(hist -since "2099-01-01T00:00:00Z")
FUTT=$(printf '%s' "$FUT" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
[ "$FUTT" = 0 ] || viol "far-future window returned $FUTT rows"
ok "far-past and far-future windows answer empty without touching the counts"

# The same instant written in the operator's own offset must give the same page:
# the broker normalizes to UTC rather than comparing clock spellings.
LOCSINCE=$(python3 -c "import datetime;print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(minutes=10)).astimezone(datetime.timezone(datetime.timedelta(hours=10))).strftime('%Y-%m-%dT%H:%M:%S+10:00'))")
LOC=$(hist -since "$LOCSINCE" -until "$WINEND")
LOCT=$(printf '%s' "$LOC" | python3 -c "import json,sys; print(json.load(sys.stdin)['total'])" 2>/dev/null)
[ "$LOCT" = "$WINT" ] || viol "a +10:00 lower bound returned $LOCT rows where the UTC window returned $WINT"
# Window composes with paging: one row of the same retained set.
PG=$(hist -since "$WINSTART" -until "$WINEND" -limit 1)
PGT=$(printf '%s' "$PG" | python3 -c "import json,sys; d=json.load(sys.stdin); print(len(d['jobs']), d['total'])" 2>/dev/null)
[ "$PGT" = "1 $WINALL" ] || viol "window plus paging gave rows/total $PGT, want 1 $WINALL"
ok "an offset-bound window matches the UTC window and composes with paging"

# hist() owns stderr (it writes $D/hist.err), so the refusal reason is read there
# rather than from a redirect the helper overrides.
hist -since "2099-01-01T00:00:00Z" -until "2000-01-01T00:00:00Z" > "$D/inv.out"; rc=$?
[ "$rc" -ne 0 ] || { cat "$D/inv.out"; fail "an inverted window was answered instead of refused"; }
grep -qi "until is before since" "$D/hist.err" || fail "inverted window lost its reason: $(head -1 "$D/hist.err")"
hist -since yesterday > "$D/bad.out"; rc=$?
[ "$rc" -ne 0 ] || fail "a non-RFC3339 bound was accepted"
grep -qi "RFC3339" "$D/hist.err" || fail "bad bound lost its token: $(head -1 "$D/hist.err")"
ok "inverted window and malformed bound refuse with their reasons"

kill -9 "$HOSTPID" 2>/dev/null; wait "$HOSTPID" 2>/dev/null
lab_cleanup
echo "JOBS-HISTORY-DRILL: attention and cancelling aggregates agree with their own counts, request-id recovery resolves the same record, a created-time window answers in seconds, and a near-miss token still refuses"
