#!/usr/bin/env bash
# Explicit migration of the canonical root-owned endpoint unit.
set -euo pipefail
updater=${1:?absolute installed updater executable required}
config=${2:?absolute updater configuration required}
test "$(id -u)" = 0 || { echo 'Run as root' >&2; exit 1; }
command -v python3 >/dev/null
# Read only the non-secret paths and reject shell/systemd substitution syntax.
mapfile -t paths < <(python3 - "$updater" "$config" <<'PY'
import json,os,sys
u,c=sys.argv[1:]
d=json.load(open(c))
paths=[u,c,d["binary"],d["endpoint_config"],d["state_dir"],d["public_key"]]
for p in paths:
    if not os.path.isabs(p) or os.path.realpath(p)!=p or any(ch in p for ch in '\n\r"\\%$'):
        raise SystemExit("Canonical absolute paths without unit substitution required")
    check=p
    while check!="/":
        st=os.stat(check)
        if st.st_uid!=0 or st.st_mode & 0o022:
            raise SystemExit("Updater paths and ancestors must be root-owned, without group/other write")
        check=os.path.dirname(check)
print("\n".join(paths))
PY
)
test "${#paths[@]}" = 6 || { echo 'Path validation failed' >&2; exit 1; }
endpoint=${paths[2]}
endpoint_config=${paths[3]}
state=${paths[4]}
unit=tendril-endpoint.service
test "$(systemctl show "$unit" -p User --value)" = root
test -z "$(systemctl show "$unit" -p DropInPaths --value)" || { echo 'Existing drop-ins require explicit reconciliation' >&2; exit 1; }
current=$(systemctl show "$unit" -p ExecStart --value)
case "$current" in *"path=$endpoint ; argv[]=$endpoint -config $endpoint_config ;"*) ;; *) echo 'Endpoint action/configuration mismatch' >&2; exit 1;; esac
test "$(systemctl is-active "$unit")" = active
"$updater" -config "$config" -check-config
"$updater" -config "$config" -prepare-restart
dropin=/etc/systemd/system/tendril-endpoint.service.d/50-automatic-updates.conf
test ! -e "$dropin"
mkdir -p "$(dirname "$dropin")"
# All values were validated above; preserve account, identity and state.
printf '[Service]\nExecStart=\nExecStart="%s" -config "%s"\nKillMode=control-group\n' "$updater" "$config" > "$dropin"
if ! { systemctl daemon-reload && systemctl restart "$unit" && systemctl is-active --quiet "$unit"; }; then
    rm -- "$dropin"
    systemctl daemon-reload
    systemctl restart "$unit"
    echo 'Activation failed; previous unit action restored' >&2
    exit 1
fi
echo 'Automatic update supervisor activated. Verify fresh Connected presence and an actual remote operation.'
