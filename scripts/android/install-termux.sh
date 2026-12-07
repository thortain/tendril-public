#!/usr/bin/env bash
# Run inside the explicitly selected, initialized Termux app.
# Arguments: USB bridge base URL, endpoint SHA256, pinned broker CA SHA256,
# optional literal "boot" only when the matching Boot add-on was initialized.
set -eu
console_updates=false
if [[ ${1:-} == --console-updates ]]; then
    [[ $# -ge 8 ]] || { echo 'Expected --console-updates UPDATER SHA256 PUBLIC_KEY PIN_FILE_SHA256 before the bridge arguments' >&2; exit 2; }
    signed_updater=$2; updater_digest=$3; release_key=$4; key_digest=$5
    [[ $updater_digest =~ ^[a-f0-9]{64}$ && $key_digest =~ ^[a-f0-9]{64}$ ]]
    [[ $(sha256sum -- "$signed_updater" | cut -d ' ' -f1) == "$updater_digest" && $(sha256sum -- "$release_key" | cut -d ' ' -f1) == "$key_digest" ]]
    helpers=$(cd -- "$(dirname -- "$0")" && pwd -P)
    [[ -f "$helpers/enable-auto-updates.sh" && -f "$helpers/enable-console-updates.sh" ]] || { echo 'Stage the provisioning scripts together' >&2; exit 2; }
    [[ ! -e "$HOME/.local/share/tendril/config.json" ]] || { echo 'Use the enrolled endpoint migration helper for this installation' >&2; exit 2; }
    for tool in jq flock; do
        command -v "$tool" >/dev/null || { echo "Missing required Termux command: $tool" >&2; exit 2; }
    done
    console_updates=true
    shift 5
fi
bridge=${1:?USB loopback bridge URL required}
binary_sha=${2:?Endpoint SHA256 required}
ca_sha=${3:?Broker CA SHA256 required}
case "$bridge" in http://127.0.0.1:18765/*) ;; *) echo 'Expected the temporary USB loopback bridge' >&2; exit 2;; esac
umask 077
runtime="$HOME/.local/share/tendril"
mkdir -p "$runtime/state" "$HOME/.local/bin"
curl --fail --silent --show-error "$bridge/endpoint" -o "$runtime/endpoint.new"
printf '%s  %s\n' "$binary_sha" "$runtime/endpoint.new" | sha256sum --check --status
curl --fail --silent --show-error "$bridge/ca" -o "$runtime/broker-ca.pem.new"
printf '%s  %s\n' "$ca_sha" "$runtime/broker-ca.pem.new" | sha256sum --check --status
curl --fail --silent --show-error "$bridge/config" -o "$runtime/config.json.new"
chmod 700 "$runtime/endpoint.new"
mv "$runtime/endpoint.new" "$HOME/.local/bin/tendril-endpoint"
mv "$runtime/broker-ca.pem.new" "$runtime/broker-ca.pem"
mv "$runtime/config.json.new" "$runtime/config.json"
if $console_updates && ! jq -e '.presence_file and .presence_file != ""' "$runtime/config.json" >/dev/null; then
    mkdir -p "$runtime/presence"
    jq --arg presence "$runtime/presence/endpoint.json" '.presence_file=$presence' "$runtime/config.json" > "$runtime/config.json.new"
    mv -- "$runtime/config.json.new" "$runtime/config.json"
fi
# Enrollment exports only a public CSR. The ticket stays on the controller.
"$HOME/.local/bin/tendril-endpoint" -config "$runtime/config.json" -prepare-enrollment
report_name=${bridge##*/}
curl --fail --silent --show-error -X POST --data-binary @"$runtime/enrollment.csr" \
  "http://127.0.0.1:18765/report/$report_name-csr"
received=false
for attempt in $(seq 1 120); do
    if curl --fail --silent "$bridge/reply" -o "$runtime/enrollment-reply.json.new"; then
        mv "$runtime/enrollment-reply.json.new" "$runtime/enrollment-reply.json"
        received=true
        break
    fi
    sleep 2
done
if [ "$received" != true ]; then
    echo 'Public enrollment reply was not available; private key retained for retry.' >&2
    exit 1
fi
"$HOME/.local/bin/tendril-endpoint" -config "$runtime/config.json" \
  -complete-enrollment "$runtime/enrollment-reply.json"
printf '#!%s/bin/bash\n' "$PREFIX" > "$HOME/.local/bin/start-tendril"
cat >> "$HOME/.local/bin/start-tendril" <<'LAUNCHER'
set -eu
umask 077
runtime="$HOME/.local/share/tendril"
# The endpoint owns a nonblocking OS lock for this state directory.
# Wake-lock is deliberate during this installed agent session; Android may
# still kill the app, and force-stop requires opening Termux again.
termux-wake-lock
exec "$HOME/.local/bin/tendril-endpoint" -config "$runtime/config.json" >> "$runtime/endpoint.log" 2>&1
LAUNCHER
chmod 700 "$HOME/.local/bin/start-tendril"
if [ "${4:-}" = boot ]; then
mkdir -p "$HOME/.termux/boot"
printf '#!%s/bin/bash\n' "$PREFIX" > "$HOME/.termux/boot/10-tendril"
cat >> "$HOME/.termux/boot/10-tendril" <<'BOOT'
"$HOME/.local/bin/start-tendril" &
BOOT
chmod 700 "$HOME/.termux/boot/10-tendril"
fi
if $console_updates; then
    updater_dir="$runtime/updater"
    mkdir -m 700 -- "$updater_dir"
    install -m 600 -- "$release_key" "$updater_dir/signing.pub"
    jq -n --arg binary "$HOME/.local/bin/tendril-endpoint" --arg config "$runtime/config.json" \
        --arg state "$updater_dir" --arg pin "$updater_dir/signing.pub" --arg feed "$updater_dir/endpoint-feed.json" \
        '{binary:$binary,endpoint_config:$config,state_dir:$state,public_key:$pin,feed:$feed,manual_only:true}' > "$updater_dir/config.json"
    bash "$helpers/enable-auto-updates.sh" "$signed_updater" "$updater_dir/config.json"
    bash "$helpers/enable-console-updates.sh" "$signed_updater" "$updater_digest" "$key_digest"
fi
# nohup separates the initial launch from the installation terminal session.
nohup "$HOME/.local/bin/start-tendril" >/dev/null 2>&1 < /dev/null &
printf 'Tendril installed in Termux. Verify enrollment and a real job at the broker.\n'
