#!/usr/bin/env bash
# Add the independent signed-update manager to an enrolled Termux supervisor.
set -euo pipefail
umask 077
fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $# == 3 ]] || fail 'Usage: enable-console-updates.sh SIGNED_UPDATER UPDATER_SHA256 PIN_FILE_SHA256'
stage=$1
image_digest=$2
pin_digest=$3
[[ $image_digest =~ ^[a-f0-9]{64}$ && $pin_digest =~ ^[a-f0-9]{64}$ ]] || fail 'Invalid digest'
[[ $(id -u) != 0 && -x "$PREFIX/bin/bash" ]] || fail 'Run under the enrolled Termux app account'
runtime="$HOME/.local/share/tendril"
bin="$HOME/.local/bin"
root="$runtime/installation"
launcher="$bin/start-tendril"
nested="$runtime/updater/config.json"
owned() {
    [[ $(realpath -- "$1") == "$1" && $(stat -c %u -- "$1") == "$(id -u)" ]] || fail "Unexpected owner or path: $1"
    [[ -z $(find "$1" -maxdepth 0 -perm /022 -print) ]] || fail "Writable by another account: $1"
}
for path in "$runtime" "$bin" "$runtime/updater" "$stage" "$launcher" "$nested" "$bin/tendril-updater"; do owned "$path"; done
[[ -f $stage && -f $launcher && -f $nested ]]
digest() { sha256sum -- "$1" | cut -d ' ' -f 1; }
[[ $(digest "$stage") == "$image_digest" ]] || fail 'Signed updater digest mismatch'
pin=$(jq -er '.public_key' "$nested")
owned "$pin"
[[ $(digest "$pin") == "$pin_digest" ]] || fail 'Pinned publisher differs'
jq -e --arg cfg "$runtime/config.json" --arg endpoint "$bin/tendril-endpoint" '.endpoint_config==$cfg and .binary==$endpoint and .installation==null' "$nested" >/dev/null
[[ ! -L $root ]]
mkdir -p -m 700 -- "$root"
owned "$root"
exec 9>"$root/provision.lock"
flock -n 9 || fail 'Another installation is in progress'
replace_from() {
    local source=$1 dest=$2 mode=$3 tmp
    [[ ! -L $dest ]] || fail 'Unexpected output link'
    tmp=$(mktemp "$(dirname "$dest")/.install.XXXXXXXX")
    install -m "$mode" -- "$source" "$tmp" && mv -f -- "$tmp" "$dest" || { rm -f -- "$tmp"; return 1; }
}
manager="$root/tendril-installation"
if [[ -e $manager ]]; then
    owned "$manager"
    [[ $(digest "$manager") == "$image_digest" ]] || fail 'A different management service is installed'
else
    replace_from "$stage" "$manager" 700
fi
cfg="$root/manager.json"
if [[ ! -f $cfg ]]; then
    tmp=$(mktemp "$root/config.XXXXXXXX")
    jq -n --arg b "$bin/tendril-endpoint" --arg c "$runtime/config.json" --arg s "$root/state" --arg k "$pin" --arg sb "$bin/tendril-updater" --arg sc "$nested"         '{binary:$b,endpoint_config:$c,state_dir:$s,public_key:$k,feed:"broker://release/installation.json",manual_only:true,supervisor_control:true,installation:{supervisor_binary:$sb,supervisor_config:$sc}}' > "$tmp"
    mv -- "$tmp" "$cfg"
fi
owned "$cfg"
old='exec "$HOME/.local/bin/tendril-updater" -config '
grep -Fqx "$old$nested" "$launcher" || fail 'Existing launcher does not start the configured supervisor'
if ! jq -e '.manual_only==true' "$nested" >/dev/null; then
    [[ -f "$root/supervisor.before.json" ]] || cp -p -- "$nested" "$root/supervisor.before.json"
    tmp=$(mktemp "$runtime/updater/manual.XXXXXXXX")
    jq '.manual_only=true' "$nested" > "$tmp"
    mv -- "$tmp" "$nested"
    if ! "$manager" -config "$cfg" -check-config; then
        replace_from "$root/supervisor.before.json" "$nested" 600
        fail 'Manager preflight failed; restored original supervisor configuration'
    fi
else
    "$manager" -config "$cfg" -check-config
fi
# The existing launcher retains its wake-lock and foreground supervisor behavior.
start_line='"$HOME/.local/share/tendril/installation/start-manager"'
tmp=$(mktemp "$root/start.XXXXXXXX")
printf '#!%s/bin/bash\n' "$PREFIX" > "$tmp"
cat >> "$tmp" <<'START'
set -eu
umask 077
dir="$HOME/.local/share/tendril/installation"
(
    flock -x 8
    if test -f "$dir/manager.pid"; then
        read -r process < "$dir/manager.pid" || process=''
        case "$process" in ''|*[!0-9]*) ;; *)
            if test "$(readlink "/proc/$process/exe" 2>/dev/null || :)" = "$dir/tendril-installation"; then exit 0; fi ;;
        esac
    fi
    nohup setsid "$PREFIX/bin/bash" -c '
        dir=$1
        printf "%s\n" "$$" > "$dir/manager.pid"
        exec "$dir/tendril-installation" -config "$dir/manager.json"
    ' start-manager "$dir" </dev/null >"$dir/last-start.log" 2>&1 8>&- 9>&- &
) 8>"$dir/start.lock"
START
replace_from "$tmp" "$root/start-manager" 700
rm -- "$tmp"
if ! grep -Fqx "$start_line" "$launcher"; then
    [[ -f "$root/launcher.before" ]] || cp -p -- "$launcher" "$root/launcher.before"
    tmp=$(mktemp "$bin/.start.XXXXXXXX")
    awk -v insert="$start_line" -v found="$old$nested" '$0==found {print insert} {print}' "$launcher" > "$tmp"
    chmod 700 "$tmp"
    mv -- "$tmp" "$launcher"
fi
"$root/start-manager"
for ((attempt=0; attempt<12; attempt++)); do
    process=$(cat "$root/manager.pid" 2>/dev/null || true)
    if [[ $process =~ ^[0-9]+$ && $(readlink "/proc/$process/exe" 2>/dev/null || true) == "$manager" ]] &&
        jq -e --argjson now "$(date +%s)" '
          .available and .installation and .manual_only and
          ((.updated | sub("\\.[0-9]+Z$"; "Z") | fromdateiso8601) as $t | ($now-$t >= -5 and $now-$t <= 20))
        ' "$root/state/updater-public-status.json" 2>/dev/null >/dev/null; then
        echo 'Independent Termux update manager ready'
        exit 0
    fi
    sleep 1
done
fail 'Manager did not publish readiness; inspect installation/last-start.log'
