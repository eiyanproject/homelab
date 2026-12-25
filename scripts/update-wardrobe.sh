#!/usr/bin/env bash
# Updates the wardrobe box (CT 119):
#   1. pulls this checkout and re-runs the new copy
#   2. snapshots the CT (the newest 3 are kept) and prints the rollback command
#   3. runs the Ansible role, which switches to the newest images. If the new
#      version does not answer /readyz within 3 minutes, the one before is
#      started again by itself (services/wardrobe/deploy.sh)
#   4. checks from here that the app answers
#
# RUN THIS ON THE PROXMOX HOST, as root:
#
#   /home/scripts/homelab/scripts/update-lxc.sh wardrobe                    # what is new, what the role would change
#   /home/scripts/homelab/scripts/update-lxc.sh wardrobe --yes              # update
#   /home/scripts/homelab/scripts/update-lxc.sh wardrobe --rollback --yes   # back to the version before
#
# (update-lxc.sh wardrobe hands over to this script.) First install:
# scripts/create-lxc.sh wardrobe.
set -euo pipefail

CTID=119
GUEST=wardrobe
APP=${WARDROBE_URL:-http://192.168.0.119:8080}
APP_REPO=https://github.com/eiyanproject/wardrobe.git

main() {
  local here root steps
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures
  steps=${HOMELAB_STEPS:-$here}

  local confirm=no back=no args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --rollback) back=yes; shift ;;
      -h|--help) sed -n '2,19p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  local node name
  node=$(ct_node "$CTID")
  [[ -n "$node" ]] || die "CT $CTID does not exist - install it with scripts/create-lxc.sh wardrobe"
  name=$(pvesh get "/nodes/$node/lxc/$CTID/config" --output-format json | python3 -c 'import json, sys; print(json.load(sys.stdin).get("hostname", ""))')
  [[ "$name" == "$GUEST" ]] || die "CT $CTID is ${name:-another guest}, not the wardrobe - nothing was changed"
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1

  echo
  echo "  running now   $(running) (commit)"

  if [[ $back == yes ]]; then
    run_on "$node" pct exec "$CTID" -- /opt/wardrobe/deploy.sh status | sed 's/^/  /'
    [[ $confirm == yes ]] || { echo; echo "plan only - nothing changed. Run again with --yes to go back to the version before."; return 0; }
    run_on "$node" pct exec "$CTID" -- /opt/wardrobe/deploy.sh rollback
    check
    return 0
  fi

  if [[ $confirm != yes ]]; then
    echo "  on GitHub     $(git ls-remote "$APP_REPO" refs/heads/main 2>/dev/null | cut -c1-7) (its images are ready once its checks are green)"
    say "what the role would change (check mode, from the checkout as it is now):"
    "$steps/ansible.sh" "$GUEST"
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  say "update"
  if ! "$steps/ansible.sh" "$GUEST" --yes; then
    local now
    now=$(running)
    [[ "$now" == "not answering" ]] ||
      die "the update failed (see above), but the app works: $now is running. Nothing more is needed until the cause is fixed"
    die "the update failed (see above) and the app does not answer. To put the whole container back, data included, run on $node the pct rollback command printed above, then: pct start $CTID"
  fi
  check
}

# check: the app answers over the LAN, not only inside the CT.
check() {
  wait_for "the app ($APP/readyz)" 180 curl -fsS -m 3 -o /dev/null "$APP/readyz"
  say "done - $APP is up ($(running))"
  echo "  readiness: $(curl -sS -m 10 "$APP/readyz" 2>/dev/null || echo 'no answer')"
}

# running: the commit the app reports, or "not answering".
running() {
  local c
  c=$(curl -fsS -m 5 "$APP/metrics" 2>/dev/null | sed -nE 's/^wardrobe_build_info\{.*commit="([^"]*)".*/\1/p' || true)
  echo "${c:-not answering}"
}

main "$@"
