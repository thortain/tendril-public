#!/usr/bin/env bash
# lab-common.sh - shared containment for Tendril lab drills (N1).
#
# Ownership model, deliberately strict:
#   - cleanup touches ONLY this run's recorded child PIDs. No pkill by name
#     or path pattern: patterns match other checkouts and installed services,
#     and an installed host is not this lab's business.
#   - scratch allocation is checked at every step; a failed mktemp/cd aborts
#     rather than yielding "" that mkdir later "fixes" in the wrong place.
#   - scratch may never resolve inside the checkout (protects live state dirs
#     and the repo working tree from drill cleanup).
#   - no deployment-specific network defaults: the listener address comes
#     from TENDRIL_DRILL_IP or from this machine's preferred private IPv4;
#     a personal/dev-host address is never hardcoded here.
#   - listener/API ports default to OS-chosen free ports (crash-resistant:
#     even a drill killed with SIGKILL cannot collide with a later run).
# Leaked processes after `kill -9` of the drill itself: traps cannot run, so
# those linger until stopped by hand - documented, not half-automated.
#
# Usage (each drill):
#   . "$(dirname -- "${BASH_SOURCE[0]}")/lab-common.sh"
#   lab_init <prefix>            # sets LAB_TMPROOT (scratch root), fails closed
#   lab_ports p1 p2              # sets variables p1=,p2= to free ports
#   lab_listen_ip / lab_cidr     # print the address/CIDR (env-overridable)
#   lab_spawn NAME CMD ARGS...   # start child, record its PID, log to $SCRATCH/NAME.log
#   lab_force_fail               # optional early abort point (selftest hook)

lab_T=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)

lab_fail(){ echo "lab-common: $1" >&2; return 1; }
lab_observe(){ python3 "$lab_T/scripts/lab/lab-observe.py" "$@"; }
lab_wait_device(){
  local config=$1 device=$2 route=$3 want=$4 view state i
  for i in $(seq 1 40); do
    view=$("$lab_T/bin/tendril" devices -config "$config") || return 1
    state=$(printf '%s' "$view" | lab_observe device "$device" "$route") || return 1
    [ "$state" = "$want" ] && return 0
    sleep 0.25
  done
  echo "DRILL-FAIL: exact device route never became $want" >&2
  return 1
}

lab_init(){
  local prefix=${1:?lab_init needs a prefix}
  local base
  if [ -n "${TENDRIL_DRILL_DIR:-}" ]; then
    base=$TENDRIL_DRILL_DIR
  else
    base=$(mktemp -d "${TMPDIR:-/tmp}/${prefix}.XXXXXXXX") || { echo "DRILL-FAIL: scratch allocation failed" >&2; return 1; }
  fi
  [ -d "$base" ] || { echo "DRILL-FAIL: scratch directory does not exist: $base" >&2; return 1; }
  SCRATCH=$(cd -- "$base" 2>/dev/null && pwd -P) || { echo "DRILL-FAIL: could not enter scratch directory: $base" >&2; return 1; }
  [ -n "$SCRATCH" ] || { echo "DRILL-FAIL: scratch resolved to an empty path" >&2; return 1; }
  case $SCRATCH in
    "$lab_T"|"$lab_T"/*) echo "DRILL-FAIL: scratch must not live inside the checkout ($SCRATCH)" >&2; return 1;;
  esac
  export SCRATCH
  LAB_TMPROOT=$SCRATCH
  LAB_PIDS=()
  trap 'lab_cleanup' EXIT
}

lab_cleanup(){
  local p running
  running=" $(jobs -pr | tr '\n' ' ') "
  for p in "${LAB_PIDS[@]:-}"; do
    case "$running" in *" $p "*) kill "$p" 2>/dev/null || true;; esac
  done
  sleep 0.3
  running=" $(jobs -pr | tr '\n' ' ') "
  for p in "${LAB_PIDS[@]:-}"; do
    case "$running" in *" $p "*) kill -9 "$p" 2>/dev/null || true;; esac
    wait "$p" 2>/dev/null || true
  done
}

lab_start(){
  # lab_start LOGNAME CMD ARGS...: start CMD directly (no subshell) so the
  # recorded PID is the real process and signals reach it.
  local name=${1:?lab_start needs a log name}; shift
  # append: restarts of the same role (crash drills) must not clobber
  # earlier generations' logs - the drill greps history across restarts.
  "$@" >>"$SCRATCH/$name.log" 2>&1 &
  LAB_LAST_PID=$!
  LAB_PIDS+=("$LAB_LAST_PID")
  if [ -n "${TENDRIL_DRILL_PID_LOG:-}" ]; then printf '%s\n' "$LAB_LAST_PID" >> "$TENDRIL_DRILL_PID_LOG"; fi
  if [ "${TENDRIL_DRILL_FORCE_FAIL:-}" = 2 ]; then
    echo "DRILL-FAIL: forced mid-spawn failure for selftest (cleanup trap must still own only this run's PIDs)"
    exit 1
  fi
}

lab_ports(){
  local readvars=("$@")
  local n=${#readvars[@]}
  local got
  got=$(python3 - "$n" <<'PY'
import socket,sys
n=int(sys.argv[1]); ports=[]; sockets=[]
for _ in range(n):
    s=socket.socket(); s.bind(("0.0.0.0",0)); ports.append(str(s.getsockname()[1])); sockets.append(s)
print(" ".join(ports))
for s in sockets: s.close()
PY
) || { echo "DRILL-FAIL: free-port allocation failed" >&2; return 1; }
  local i v
  # Name the allocation: a later bind failure can then be correlated with the
  # port that was handed out, and the probe's own limitation is on the record -
  # probing then closing is still a race, it is just now a race on the address
  # family the drills actually bind (wildcard, not loopback-only).
  printf 'lab_ports: allocated %s (probed free on 0.0.0.0 wildcard; probe-then-close is not atomic)\n' "$got" >&2
  for i in "${!readvars[@]}"; do
    v=${readvars[$i]}
    printf -v "$v" '%s' "$(echo "$got" | cut -d' ' -f$((i+1)))"
  done
}

lab_listen_ip(){
  if [ -n "${TENDRIL_DRILL_IP:-}" ]; then echo "$TENDRIL_DRILL_IP"; return; fi
  python3 - <<'PY'
import socket
s=socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
ip=""
for target in (("192.168.1.1",8),("10.0.0.1",8),("172.16.0.1",8)):
    try:
        s.connect(target)
        ip=s.getsockname()[0]
        if not ip.startswith("127."): break
    except OSError:
        continue
s.close()
print(ip)
PY
}

lab_cidr(){
  if [ -n "${TENDRIL_DRILL_CIDR:-}" ]; then echo "$TENDRIL_DRILL_CIDR"; return; fi
  local ip
  ip=$(lab_listen_ip)
  [ -n "$ip" ] && echo "${ip%.*}.0/24"
}

lab_force_fail(){
  if [ "${TENDRIL_DRILL_FORCE_FAIL:-}" = 1 ]; then
    echo "DRILL-FAIL: forced failure for selftest (TENDRIL_DRILL_FORCE_FAIL=$TENDRIL_DRILL_FORCE_FAIL)"
    exit 1
  fi
}
lab_sha256(){
  # portable sha256 (macOS shasum absent from runners; BSD/GNU split again)
  python3 -c "import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],'rb').read()).hexdigest())" "$1"
}
