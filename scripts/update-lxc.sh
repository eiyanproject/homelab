#!/usr/bin/env bash
# Updates the platform box (CT 117) to this repo's main:
#   1. pulls this checkout and re-runs the new copy
#   2. snapshots the CT (the newest 3 are kept) and prints the rollback command
#   3. runs the Ansible role: it changes only what differs, rebuilds the panel
#      only when its code changed, and never writes a setting the panel owns
#   4. waits for the panel's /readyz; if it does not come back, says so and
#      points at the snapshot
#
# RUN THIS ON THE PROXMOX HOST, in the checkout /home/scripts/homelab.
#
#   scripts/update-lxc.sh          # what is new on GitHub, what the role would change; changes nothing
#   scripts/update-lxc.sh --yes    # update
#
# First install: scripts/create-lxc.sh.
set -euo pipefail

CTID=117
GUEST=platform
PANEL=${PLATFORM_PANEL_URL:-http://192.168.0.117:8080}

main() {
  local here root steps
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures
  steps=${HOMELAB_STEPS:-$here}

  local confirm=no args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      -h|--help) sed -n '2,15p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ -n "$(ct_node "$CTID")" ]] || die "CT $CTID does not exist - install it with scripts/create-lxc.sh"
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1

  local running
  running=$(curl -fsS -m 5 "$PANEL/metrics" 2>/dev/null | sed -nE 's/^platform_build_info\{.*commit="([^"]*)".*/\1/p' || true)
  echo
  echo "  panel now   ${running:-not answering} (commit)"
  echo "  checkout    $(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo '?')"

  if [[ $confirm != yes ]]; then
    if git -C "$root" fetch -q 2>/dev/null; then
      local new line
      new=$(git -C "$root" log --oneline 'HEAD..@{upstream}' 2>/dev/null || true)
      if [[ -z "$new" ]]; then
        echo "  on GitHub   nothing new"
      else
        echo "  on GitHub   $(wc -l <<<"$new") new commit(s); --yes pulls them first:"
        while read -r line; do echo "                $line"; done <<<"$new"
      fi
    fi
    say "what the role would change (check mode, from the checkout as it is now):"
    "$steps/ansible.sh" "$GUEST"
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  say "update"
  "$steps/ansible.sh" "$GUEST" --yes

  local i
  for ((i = 0; i < 180; i += 5)); do
    if curl -fsS -m 3 -o /dev/null "$PANEL/readyz" 2>/dev/null; then
      say "done - $PANEL is up ($(curl -fsS -m 5 "$PANEL/metrics" 2>/dev/null | sed -nE 's/^platform_build_info\{.*commit="([^"]*)".*/\1/p' || true))"
      return 0
    fi
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  die "the panel did not answer $PANEL/readyz within 3 minutes. Look at the Status page or /var/log/messages in CT $CTID; to go back, use the pct rollback command printed above"
}

main "$@"
