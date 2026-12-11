#!/usr/bin/env bash
# Keeps updates and CI jobs apart (the box's disk can't hold both at once).
#   runners.sh drain    no new jobs (the panel's pause flag); idle runners
#                       stop now, a running job finishes first. Waits up to
#                       DRAIN_TIMEOUT seconds (60 min), then puts things back
#                       and fails, so the update stops before changing anything.
#   runners.sh resume   lifts the pause, only if drain set it: a pause the
#                       owner or the disk guard made stays.
# Run by the Ansible role before and after an update (create-lxc/update-lxc).
#   /opt/platform/runners.sh
set -euo pipefail

STATE=${PLATFORM_STATE:-/var/lib/platform}
FLAG=$STATE/runners-paused
MARK=$STATE/runners-paused-for-update
TIMEOUT=${DRAIN_TIMEOUT:-3600}
EVERY=${DRAIN_EVERY:-15}

# A runner container is busy while its job worker runs.
busy() { grep -q 'Runner\.Worker' <<< "$(docker top "$1" -eo pid,args 2>/dev/null)"; }

drain() {
  command -v docker >/dev/null || { echo "drain: no docker yet (first install), nothing to drain"; return 0; }
  mkdir -p "$STATE"
  if [[ -e "$FLAG" && ! -e "$MARK" ]]; then
    echo "drain: runners already paused (owner or disk guard) - left as they are"
  else
    date -u +%FT%TZ > "$MARK"
    [[ -e "$FLAG" ]] || date -u +%FT%TZ > "$FLAG"
  fi
  local waited=0 names name running
  while :; do
    running=""
    names=$(docker ps --filter label=homelab.part=ci --filter name=gh-runner- --format '{{.Names}}')
    for name in $names; do
      if busy "$name"; then
        running="$running $name"
      else
        docker rm -f "$name" >/dev/null 2>&1 || true
      fi
    done
    if [[ -z "$running" ]]; then
      echo "drain: no job running"
      return 0
    fi
    if (( waited >= TIMEOUT )); then
      [[ -e "$MARK" ]] && rm -f "$FLAG" "$MARK"
      echo "drain: a job is still running after $((TIMEOUT / 60)) min:$running - runners put back; run the update again later" >&2
      return 1
    fi
    echo "drain: waiting for the running job:$running"
    sleep "$EVERY"
    waited=$((waited + EVERY))
  done
}

resume() {
  if [[ -e "$MARK" ]]; then
    rm -f "$FLAG" "$MARK"
    echo "resume: runners back on"
  else
    echo "resume: not paused by an update - left as it is"
  fi
}

case "${1:-}" in
  drain) drain ;;
  resume) resume ;;
  *) sed -n '2,11p' "$0"; exit 2 ;;
esac
