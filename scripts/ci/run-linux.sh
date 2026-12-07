#!/usr/bin/env bash
# Existing Linux coverage, suitable for a dedicated unprivileged CI worker.
set -euo pipefail

suite=${1:-all}
case "$suite" in native|lab|all) ;; *) echo 'usage: run-linux.sh [native|lab|all]' >&2; exit 2;; esac
[[ $(id -u) -ne 0 ]] || { echo 'CI must run as an unprivileged account' >&2; exit 1; }
root=${TENDRIL_CI_SOURCE_ROOT:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd -P)}
cd "$root"
[[ -f go.mod ]] || { echo 'Source checkout has no go.mod' >&2; exit 1; }
export GOMAXPROCS=${GOMAXPROCS:-4}
export GOFLAGS=${GOFLAGS:--p=2}
# The runner checks capacity on its work volume. Go otherwise builds in /tmp,
# which can be on a much smaller OS volume even when the work disk has room.
# Reuse the job-owned scratch managed by the runner hooks; do not clean or
# resize any unrelated filesystem here. Other tools' temporary files follow it.
if [[ -n ${RUNNER_TEMP:-} ]]; then
  [[ -d $RUNNER_TEMP && -w $RUNNER_TEMP ]] || { echo 'Runner temporary directory must exist and be writable' >&2; exit 1; }
  export TMPDIR="$RUNNER_TEMP"
  export GOTMPDIR="$RUNNER_TEMP"
fi
for command in go git python3 curl lsof ip timeout sha256sum; do
  command -v "$command" >/dev/null || { echo "Missing CI dependency: $command" >&2; exit 1; }
done
[[ $(go env GOVERSION) == go1.27.3 ]] || { echo 'CI requires Go 1.27.3' >&2; exit 1; }

if [[ $suite == native || $suite == all ]]; then
  echo '::group::Go tests'
  go test -timeout 8m ./...
  echo '::endgroup::'
  echo '::group::Go vet'
  go vet ./...
  echo '::endgroup::'
  echo '::group::Command builds'
  mkdir -p artifacts/linux-amd64
  go build -trimpath -o artifacts/linux-amd64/ ./cmd/...
  git rev-parse HEAD > artifacts/linux-amd64/SOURCE_COMMIT
  (cd artifacts/linux-amd64 && find . -maxdepth 1 -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
  echo '::endgroup::'
fi

if [[ $suite == lab || $suite == all ]]; then
  command -v pwsh >/dev/null || { echo 'PowerShell is required for the existing PosixSmoke coverage' >&2; exit 1; }
  if [[ -z ${TENDRIL_DRILL_IP:-} ]]; then
    TENDRIL_DRILL_IP=$(ip -j -4 address show scope global | python3 -c '
import ipaddress,json,sys
nets=[ipaddress.ip_network(s) for s in ("10.0.0.0/8","172.16.0.0/12","192.168.0.0/16")]
for nic in json.load(sys.stdin):
    for addr in nic.get("addr_info",[]):
        value=ipaddress.ip_address(addr["local"])
        if any(value in net for net in nets):
            print(value); sys.exit(0)
sys.exit("No private IPv4 address is available for the isolated lab")')
  fi
  python3 - "$TENDRIL_DRILL_IP" <<'PY'
import ipaddress,sys
value=ipaddress.ip_address(sys.argv[1])
assert any(value in ipaddress.ip_network(s) for s in ("10.0.0.0/8","172.16.0.0/12","192.168.0.0/16")), "Lab address must be RFC1918 IPv4"
PY
  export TENDRIL_DRILL_IP
  export TENDRIL_DRILL_CIDR="$TENDRIL_DRILL_IP/32"
  go build -o bin/ ./cmd/...
  python3 scripts/lab/test-lab-observe.py
  echo '::group::Lab process and scratch containment'
  timeout --kill-after=10s 3m bash scripts/lab/lab-hygiene-selftest.sh
  echo '::endgroup::'
  for drill in execution-semantics security-boundaries dashboard-api restore-fencing mcp-stdio identity-lifecycle job-crash-boundary cancellation files-transfer jobs-history retention-sweep terminal-sessions offline-queue transfer-resume termux-uninstall-selector update-release-chain update-live-swap update-rollback; do
    echo "::group::$drill drill"
    timeout --kill-after=10s 3m bash "scripts/lab/$drill-drill.sh"
    echo '::endgroup::'
  done
  echo '::group::PowerShell execution semantics (PosixSmoke)'
  timeout --kill-after=10s 3m pwsh -NoProfile -File scripts/lab/execution-semantics-drill.ps1 -PosixSmoke -ListenIP "$TENDRIL_DRILL_IP"
  echo '::endgroup::'
fi
