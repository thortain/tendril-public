#!/usr/bin/env bash
# Live UPDATE-01 chain drill (bash twin of update-release-chain-drill.ps1):
# sign -> serve -> verify -> fetch -> verify-binary -> swap. Every rejection
# is ASSERTED, not printed: a deliberately broken outcome must fail this drill
# (N2 - exact machine tokens + non-zero exit, never "an error appeared").
# Dev-host rehearsal only.
# Usage: update-release-chain-drill.sh  (scratch under a temp dir; safe to
# re-run; never a pilot-host action)
set -u
# shellcheck source=lab-common.sh
. "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
lab_init tendril-release-drill || exit 1
D=$SCRATCH
lab_force_fail
BUILT=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(minutes=1)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
EXPIRES=$(python3 -c 'import datetime; print((datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(days=30)).strftime("%Y-%m-%dT%H:%M:%SZ"))')
T=$lab_T
export PATH=/opt/homebrew/bin:$PATH
B=$(go env GOOS); A=$(go env GOARCH)
lab_ports p1 || exit 1
HTTPPORT=${TENDRIL_DRILL_HTTP:-$p1}
mkdir -p "$D/serve" "$D/bin"
fail(){ echo "DRILL-FAIL: $1"; exit 1; }
ok(){ echo "ok: $1"; }
say(){ printf '%s\n' "$1"; }
# rejects LABEL EXPECTED_TOKEN CMD... - the CLI must exit NON-ZERO and its
# output must carry the exact machine token. A gate that accepted a broken
# artifact (exit 0) fails here, and so does any rejection that lost its code.
rejects(){ local label=$1 want=$2; shift 2
  local out rc
  out=$("$@" 2>&1); rc=$?
  if [ "$rc" -eq 0 ]; then fail "$label: exit 0 - the gate accepted a broken artifact: $out"; fi
  printf '%s\n' "$out" | grep -qF -- "$want" || fail "$label: exit=$rc but no '$want' in: $out"
  ok "$label rejected exactly as specified (exit=$rc, $want)"
}
cd "$T" || exit 1

go build -trimpath -ldflags "-X github.com/thortain/tendril-public/internal/protocol.BuildVersion=0.2.0" -o "$D/serve/tendril-endpoint-$B-$A" ./cmd/tendril-endpoint || fail "candidate build"
go build -trimpath -o "$D/bin/agent" ./cmd/tendril-endpoint || fail "prior build"

./bin/tendril update keygen -key "$D/sign.key" -out "$D/pub.key" >/dev/null || fail keygen
SHA=$(lab_sha256 "$D/serve/tendril-endpoint-$B-$A")
SIZE=$(wc -c < "$D/serve/tendril-endpoint-$B-$A" | tr -d ' ')
cat > "$D/manifest.json" <<EOF
{"version":"0.2.0","built":"$BUILT","expires":"$EXPIRES","artifacts":[{"os":"$B","arch":"$A","file":"tendril-endpoint-$B-$A","sha256":"$SHA","size":$SIZE}]}
EOF
./bin/tendril update sign -file "$D/manifest.json" -key "$D/sign.key" -out "$D/env.json" >/dev/null || fail sign
./bin/tendril update keygen -key "$D/other.key" -out "$D/other.pub" >/dev/null || fail keygen2

lab_start srv python3 -m http.server "$HTTPPORT" --bind 127.0.0.1 --directory "$D/serve"
BASEURL=http://127.0.0.1:$HTTPPORT
for i in $(seq 1 15); do curl -sf -o /dev/null "$BASEURL/tendril-endpoint-$B-$A" && break; sleep 1; done
curl -sf -o /dev/null "$BASEURL/tendril-endpoint-$B-$A" || fail "artifact server never became ready on $HTTPPORT"

say "== verify (good manifest, trusted key) =="
VOUT=$(./bin/tendril update verify -envelope "$D/env.json" -pubkey "$D/pub.key" 2>&1) || fail "good manifest rejected: $VOUT"
printf '%s\n' "$VOUT" | python3 -c "import json,sys; d=json.load(sys.stdin); assert d['version']=='0.2.0'" || fail "good verify payload wrong: $VOUT"
ok "good chain verifies"

say "== untrusted publisher key rejects =="
rejects untrusted UPDATE_UNTRUSTED ./bin/tendril update verify -envelope "$D/env.json" -pubkey "$D/other.pub"

say "== tampered manifest (version bumped after signing) rejects =="
python3 - "$D" <<'PY'
import json,sys
d=json.load(open(sys.argv[1]+'/env.json')); d["manifest"]["version"]="0.3.0"
json.dump(d,open(sys.argv[1]+'/env-tampered.json','w'))
PY
rejects tampered-manifest UPDATE_UNTRUSTED ./bin/tendril update verify -envelope "$D/env-tampered.json" -pubkey "$D/pub.key"

say "== expired manifest rejects at verify (valid fields, real clock) =="
python3 - "$D" <<'PY'
import json,sys
m=json.load(open(sys.argv[1]+'/manifest.json')); import datetime; now=datetime.datetime.now(datetime.timezone.utc); m["built"]=(now-datetime.timedelta(days=2)).strftime("%Y-%m-%dT%H:%M:%SZ"); m["expires"]=(now-datetime.timedelta(days=1)).strftime("%Y-%m-%dT%H:%M:%SZ")
json.dump(m,open(sys.argv[1]+'/manifest-exp.json','w'))
PY
./bin/tendril update sign -file "$D/manifest-exp.json" -key "$D/sign.key" -out "$D/env-exp.json" >/dev/null || fail sign-exp
rejects expired UPDATE_EXPIRED ./bin/tendril update verify -envelope "$D/env-exp.json" -pubkey "$D/pub.key"

say "== disallowed downgrade (older candidate, no -allow-downgrade) =="
python3 - "$D" <<'PY'
import json,sys
m=json.load(open(sys.argv[1]+'/manifest.json')); m["version"]="0.0.5"
json.dump(m,open(sys.argv[1]+'/manifest-old.json','w'))
PY
./bin/tendril update sign -file "$D/manifest-old.json" -key "$D/sign.key" -out "$D/env-old.json" >/dev/null || fail sign-old
rejects downgrade UPDATE_DOWNGRADE ./bin/tendril update verify -envelope "$D/env-old.json" -pubkey "$D/pub.key"

say "== fetch + verify-binary (hash gate) =="
./bin/tendril update fetch -envelope "$D/env.json" -pubkey "$D/pub.key" -base-url "$BASEURL" -out "$D/bin/staged" >/dev/null || fail fetch
FSHA=$(lab_sha256 "$D/bin/staged")
[ "$FSHA" = "$SHA" ] || fail "fetched artifact hash differs from the manifest"
./bin/tendril update verify-binary -envelope "$D/env.json" -pubkey "$D/pub.key" -out "$D/bin/staged" >/dev/null || fail "clean staged artifact rejected by verify-binary"
ok "fetched artifact hash matches manifest and verifies"

say "== tampered staged bytes reject at verify-binary =="
printf 'x' >> "$D/bin/staged"
rejects staged-tamper UPDATE_CANDIDATE_MISMATCH ./bin/tendril update verify-binary -envelope "$D/env.json" -pubkey "$D/pub.key" -out "$D/bin/staged"

say "== re-fetch clean, then swap with expectation =="
./bin/tendril update fetch -envelope "$D/env.json" -pubkey "$D/pub.key" -base-url "$BASEURL" -out "$D/bin/staged" >/dev/null || fail refetch
PV=$("$D/bin/agent" -version 2>&1)
[ "$PV" != "0.2.0" ] || fail "prior binary already reported the candidate version"
SOUT=$(./bin/tendril update swap -binary "$D/bin/agent" -staged "$D/bin/staged" -expect-version 0.2.0 2>&1) || fail "good swap refused: $SOUT"
printf '%s\n' "$SOUT" | python3 -c "import json,sys; d=json.load(sys.stdin); assert d['applied_version']=='0.2.0'; assert 'tendril-backup' in d['backup_path']" || fail "swap payload wrong: $SOUT"
NV=$("$D/bin/agent" -version 2>&1)
[ "$NV" = "0.2.0" ] || fail "installed binary reports '$NV' after the swap"
ls "$D/bin" | grep -q tendril-backup || fail "swap left no retained prior-version backup"
ok "swap applied: live path reports 0.2.0, prior version retained as backup"

say "== wrong expect-version refuses, installed binary untouched =="
./bin/tendril update fetch -envelope "$D/env.json" -pubkey "$D/pub.key" -base-url "$BASEURL" -out "$D/bin/staged2" >/dev/null || fail fetch2
rejects expect-refusal "refusing to install" ./bin/tendril update swap -binary "$D/bin/agent" -staged "$D/bin/staged2" -expect-version 9.9.9
NV2=$("$D/bin/agent" -version 2>&1)
[ "$NV2" = "0.2.0" ] || fail "refused swap mutated the installed binary ('$NV2')"
ok "installed binary still 0.2.0 after the refused swap"

echo "RELEASE-CHAIN-DRILL: every gate asserted exactly - any broken outcome fails this drill, not just prints"
