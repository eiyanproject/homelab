#!/usr/bin/env bash
# Updates the wiki box (CT 118) to this repo's main:
#   1. pulls this checkout and re-runs the new copy
#   2. snapshots the CT (the newest 3 are kept) and prints the rollback command
#   3. runs the Ansible role: newest images (the old Outline image goes first
#      when the 6 GB disk is short), wiki-sync rebuilt only when its code
#      changed, generated secrets never rewritten
#   4. waits for wiki-sync's /healthz, then shows its /readyz checks
#
# RUN THIS ON THE PROXMOX HOST, as root:
#
#   /home/scripts/homelab/scripts/update-lxc.sh wiki          # what is new, what the role would change
#   /home/scripts/homelab/scripts/update-lxc.sh wiki --yes    # update
#
# (update-lxc.sh wiki hands over to this script.) First install:
# scripts/create-lxc.sh wiki.
set -euo pipefail

CTID=118
GUEST=wiki
SYNC=${WIKI_SYNC_URL:-http://192.168.0.118:8090}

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
      -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ -n "$(ct_node "$CTID")" ]] || die "CT $CTID does not exist - install it with scripts/create-lxc.sh wiki"
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1

  echo
  echo "  wiki-sync now  $(running) (commit)"
  echo "  checkout       $(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo '?')"

  if [[ $confirm != yes ]]; then
    if git -C "$root" fetch -q 2>/dev/null; then
      local new line
      new=$(git -C "$root" log --oneline 'HEAD..@{upstream}' 2>/dev/null || true)
      if [[ -z "$new" ]]; then
        echo "  on GitHub      nothing new"
      else
        echo "  on GitHub      $(wc -l <<<"$new") new commit(s); --yes pulls them first:"
        while read -r line; do echo "                   $line"; done <<<"$new"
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
    if curl -fsS -m 3 -o /dev/null "$SYNC/healthz" 2>/dev/null; then
      say "done - wiki-sync $SYNC is up ($(running))"
      echo "  readiness: $(curl -sS -m 10 "$SYNC/readyz" 2>/dev/null || echo 'no answer')"
      return 0
    fi
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  die "wiki-sync did not answer $SYNC/healthz within 3 minutes. Look at /var/log/messages in CT $CTID; to go back, use the pct rollback command printed above"
}

# running: the commit wiki-sync reports, or "not answering".
running() {
  local c
  c=$(curl -fsS -m 5 "$SYNC/metrics" 2>/dev/null | sed -nE 's/^wiki_sync_build_info\{.*commit="([^"]*)".*/\1/p' || true)
  echo "${c:-not answering}"
}

main "$@"
