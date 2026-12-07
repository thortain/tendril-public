#!/usr/bin/env bash
# Invoked only inside the enrolled Termux UID. No endpoint commands/jobs replay.
set -euo pipefail
umask 077
mode=${1:-status}
case "$mode" in status|ensure|dashboard|pause|resume) ;; *) exit 2;; esac
runtime="$HOME/.local/share/tendril"
bin="$HOME/.local/bin"
config="$runtime/config.json"
reply() { printf '{"schema":1,"agent":"%s","supervisor":%s,"companion":%s}\n' "$1" "${2:-false}" "${3:-false}"; }
command -v jq >/dev/null && command -v flock >/dev/null || { reply unknown; exit 0; }
test -f "$config" || { reply unknown; exit 0; }
mkdir -p "$runtime/companion"
exec 9>"$runtime/companion/recovery.lock"
flock -n 9 || { reply busy; exit 0; }
case "$mode" in
  pause) : > "$runtime/companion/paused"; reply paused; exit 0;;
  resume) rm -f -- "$runtime/companion/paused"; mode=ensure;;
esac
test ! -f "$runtime/companion/paused" || { reply paused; exit 0; }

# Exact argv under this app UID; never match an unrelated shell command line.
endpoint=0 updater=0 tray=0 manager=0 endpoint_pid=0 duplicates=false
scan() {
  endpoint=0 updater=0 tray=0 manager=0 endpoint_pid=0 duplicates=false
  local proc count=0
  local -a argv
  for proc in /proc/[0-9]*; do
    [[ -O "$proc" && -r "$proc/cmdline" ]] || continue
    ((count+=1)); ((count <= 1024)) || { duplicates=true; return; }
    argv=(); mapfile -d '' -t argv < "$proc/cmdline" 2>/dev/null || continue
    case "${argv[0]:-}" in
      "$bin/tendril-endpoint")
        if [[ ${#argv[@]} == 3 && ${argv[1]} == -config && ${argv[2]} == "$config" ]]; then ((endpoint+=1)); endpoint_pid=${proc##*/}; else duplicates=true; fi;;
      "$bin/tendril-updater")
        if [[ ${#argv[@]} == 3 && ${argv[1]} == -config && ${argv[2]} == "$runtime/updater/config.json" ]]; then ((updater+=1)); else duplicates=true; fi;;
      "$runtime/installation/tendril-installation")
        if [[ ${#argv[@]} == 3 && ${argv[1]} == -config && ${argv[2]} == "$runtime/installation/manager.json" ]]; then ((manager+=1)); else duplicates=true; fi;;
      "$bin/tendril-tray")
        if [[ ${#argv[@]} == 5 && ${argv[1]} == -status-file && ${argv[2]} == "$presence" && ${argv[3]} == -state-dir && ${argv[4]} == "$runtime/dashboard" ]]; then ((tray+=1)); else duplicates=true; fi;;
    esac
  done
  if ((endpoint > 1 || updater > 1 || tray > 1 || manager > 1)); then duplicates=true; fi
}
presence=$(jq -er '.presence_file | select(type == "string")' "$config") || { reply unknown; exit 0; }
case "$presence" in "$runtime/"*) ;; *) reply unknown; exit 0;; esac
scan
if $duplicates; then reply ambiguous; exit 0; fi
started=false
if [[ "$mode" == ensure ]]; then
  if ((endpoint == 0 && updater == 0)); then
    if [[ -x "$bin/tendril-updater" && -f "$runtime/updater/config.json" ]]; then
      jq -e --arg binary "$bin/tendril-endpoint" --arg config "$config" '.binary == $binary and .endpoint_config == $config' "$runtime/updater/config.json" >/dev/null || { reply unknown; exit 0; }
      timeout 5 termux-wake-lock >/dev/null 2>&1 || true
      nohup "$bin/tendril-updater" -config "$runtime/updater/config.json" </dev/null >>"$runtime/companion/supervisor.log" 2>&1 9>&- &
      started=true
    elif [[ -x "$bin/tendril-endpoint" ]]; then
      timeout 5 termux-wake-lock >/dev/null 2>&1 || true
      nohup "$bin/tendril-endpoint" -config "$config" </dev/null >>"$runtime/companion/endpoint.log" 2>&1 9>&- &
      started=true
    fi
  fi
  if ((manager == 0)) && [[ -x "$runtime/installation/start-manager" && -x "$runtime/installation/tendril-installation" ]]; then
    jq -e --arg endpoint "$config" --arg supervisor "$bin/tendril-updater" --arg nested "$runtime/updater/config.json" \
      '.manual_only == true and .supervisor_control == true and .endpoint_config == $endpoint and .installation.supervisor_binary == $supervisor and .installation.supervisor_config == $nested' \
      "$runtime/installation/manager.json" >/dev/null || { reply unknown; exit 0; }
    "$runtime/installation/start-manager" 9>&- || { reply unknown; exit 0; }
    started=true
  fi
  if ((tray == 0)) && [[ -x "$bin/tendril-tray" ]]; then
    nohup "$bin/tendril-tray" -status-file "$presence" -state-dir "$runtime/dashboard" </dev/null >>"$runtime/companion/tray.log" 2>&1 9>&- &
    started=true
  fi
fi
if [[ "$mode" == dashboard ]] && ((tray == 1)); then
  # Private RUN_COMMAND callback only: the foreground Android activity opens
  # this single-use ticket. No background activity launch or saved credential.
  timeout 8 "$bin/tendril-tray" -launch-url -state-dir "$runtime/dashboard" 2>/dev/null |
    jq -Rs '{schema:1,dashboard_url:rtrimstr("\n")}' || { reply unknown; exit 0; }
  exit 0
fi
up=false companion=false
((updater == 0)) || up=true
((tray == 0)) || companion=true
if $started; then reply starting "$up" "$companion"; exit 0; fi
if ((endpoint == 0)); then if $up; then reply starting "$up" "$companion"; else reply unknown "$up" "$companion"; fi; exit 0; fi
if [[ -f "$presence" ]] && [[ $(wc -c < "$presence") -le 8192 ]] && jq -e --argjson now "$(date +%s)" --argjson pid "$endpoint_pid" '
  .state == "Connected" and .pid == $pid and ((.updated | sub("\\.[0-9]+Z$";"Z") | fromdateiso8601) as $t | ($now - $t >= -5 and $now - $t <= 40))
' "$presence" >/dev/null 2>&1; then
  reply connected "$up" "$companion"
else
  reply reconnecting "$up" "$companion"
fi
