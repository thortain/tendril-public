#!/usr/bin/env bash
# One-shot: open this endpoint's own local Tendril page (the presence
# equivalent of the controller's "Open dashboard" action on machines that
# hold no operator credential). Pair with a Termux widget/shortcut or the
# notification tap handler of your choosing.
set -euo pipefail
command -v termux-open-url >/dev/null 2>&1 || { printf 'termux-open-url not found; install the Termux:API add-on\n' >&2; exit 1; }
termux-open-url "${TENDRIL_PAGE_URL:-http://127.0.0.1:9446/}"
