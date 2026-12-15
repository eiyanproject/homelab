#!/usr/bin/env bash
# After-update check for the platform box (CT 117): read-only, no login.
#
#   scripts/smoke.sh http://192.168.0.117:8080                          # the box
#   scripts/smoke.sh http://127.0.0.1:18080 http://127.0.0.1:18000      # dev box
#
# The second address is GlitchTip; without it, the panel's host on :8000.
# One line per check, "ok <check>" or "FAIL <check>: <why>"; exit 0 only if
# every check passed, 1 if one failed, 2 on bad usage. update-lxc.sh runs it
# last, and the update playbook (ansible/playbooks/update.yml) after each
# update. SMOKE_WAIT: seconds to wait for health (default 60).
set -uo pipefail

[[ $# -ge 1 && $# -le 2 ]] || { echo "usage: smoke.sh <panel-url> [glitchtip-url]" >&2; exit 2; }
BASE=${1%/}
GT=${2:-${BASE%:*}:8000}
GT=${GT%/}
WAIT=${SMOKE_WAIT:-60}
OK=0 FAILED=0

pass() { echo "ok $1"; OK=$((OK + 1)); }
fail() { echo "FAIL $1: $2"; FAILED=$((FAILED + 1)); }

# get URL: the body on 2xx, or nothing and a non-zero exit.
get() { curl -fsS -m 10 "$1" 2>/dev/null; }

# check NAME URL [MARKER]: 2xx and, when given, MARKER in the body.
check() {
  local body
  if ! body=$(get "$2"); then fail "$1" "$2 did not answer 2xx"; return; fi
  if [[ -n "${3:-}" && "$body" != *"$3"* ]]; then fail "$1" "$2 has no '$3'"; return; fi
  pass "$1"
}

# wait_health URL: retry every 3 s until it answers 2xx or WAIT runs out.
wait_health() {
  local end=$((SECONDS + WAIT))
  while :; do
    get "$1" >/dev/null && { pass health; return; }
    ((SECONDS >= end)) && { fail health "$1 did not answer within ${WAIT}s"; return; }
    sleep 3
  done
}

wait_health "$BASE/readyz"
if ((FAILED == 0)); then
  metrics=$(get "$BASE/metrics") || metrics=""
  if [[ "$metrics" == *"platform_build_info{"* ]]; then
    pass "version $(grep -o 'platform_build_info{[^}]*}' <<<"$metrics" | head -1)"
  else
    fail version "$BASE/metrics has no platform_build_info"
  fi
  if grep -q 'platform_part_up{part="docker"} 1' <<<"$metrics" &&
     grep -q 'platform_part_up{part="glitchtip"} 1' <<<"$metrics"; then
    pass parts
  else
    fail parts "docker or glitchtip is not up in $BASE/metrics"
  fi
  check main-page "$BASE/login" "· platform</title>"
  check glitchtip "$GT/_health/"
fi

echo "smoke: $OK ok, $FAILED failed"
((FAILED == 0))
