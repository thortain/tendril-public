#!/usr/bin/env bash
# RETIRED experiment: use the native tendril-tray notification and
# scripts/android/install-presence.sh. See docs/PRESENCE.md before migration.
# Persistent Tendril presence notification inside Termux (Android endpoint).
# Reads ONLY the endpoint's own loopback health surface; no operator credential
# is involved. Requires the Termux:API add-on (termux-api package) and a
# started endpoint with: tendril-endpoint -config <cfg> -health 127.0.0.1:<port>
#
# Usage: presence-termux.sh (foreground loop; stop with Ctrl-C). Pair with
# Termux:Boot to restart it after reboot, alongside the endpoint's own boot
# launcher. Environment: TENDRIL_HEALTH_URL (default http://127.0.0.1:9446/health),
# TENDRIL_PRESENCE_INTERVAL seconds (default 60).
set -euo pipefail

health_url=${TENDRIL_HEALTH_URL:-http://127.0.0.1:9446/health}
interval=${TENDRIL_PRESENCE_INTERVAL:-60}

# render_health: health JSON on stdin -> "<state>|<one-line summary>".
# Pure shell: Termux installs vary and Python is not guaranteed. Kept
# separate so the state machine is testable without a device.
render_health() {
  local body name
  body=$(cat)
  if [ -z "$body" ]; then
    printf 'down|Tendril agent is not answering its local health page\n'
    return
  fi
  name=$(printf '%s' "$body" | sed -n 's/.*"name":"\([^"]*\)".*/\1/p')
  [ -n "$name" ] || name=$(printf '%s' "$body" | sed -n 's/.*"device_id":"\([^"]*\)".*/\1/p')
  [ -n "$name" ] || name="Tendril"
  if printf '%s' "$body" | grep -q '"connected":true'; then
    printf 'connected|%s: connected to broker\n' "$name"
  elif printf '%s' "$body" | grep -q '"last_registered":"'; then
    printf 'disconnected|%s: was registered, now unreachable to the broker\n' "$name"
  else
    printf 'never|%s: started but never registered\n' "$name"
  fi
}

run_loop() {
  local previous="" line state text
  while :; do
    body=$(curl -fsS --max-time 5 "$health_url" 2>/dev/null || true)
    line=$(printf '%s' "$body" | render_health)
    state=${line%%|*}
    text=${line#*|}
    if [ "$state" != "$previous" ]; then
      # Exactly one persistent Tendril notification at a time: clear the
      # previous state's notification before raising the new one.
      if [ -n "$previous" ] && command -v termux-notification-remove >/dev/null 2>&1; then
        termux-notification-remove "tendril-$previous" || true
      fi
      if command -v termux-notification >/dev/null 2>&1; then
        termux-notification --id "tendril-$state" --title "Tendril" --content "$text" --priority low || true
      else
        printf 'termux-notification not found; install the Termux:API add-on\n' >&2
      fi
      previous=$state
    fi
    sleep "$interval"
  done
}

# Sourcing defines render_health/run_loop for tests; direct execution loops.
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  run_loop
fi
