#!/usr/bin/env bash
# Updates the platform box (CT 117) to this repo's main:
#   1. pulls this checkout and re-runs the new copy
#   2. stops if the CT is still the old unprivileged one (create-lxc.sh
#      --recreate makes it privileged, so the panel can mount the OMV share)
#   3. snapshots the CT (the newest 3 are kept) and prints the rollback command
#   4. runs the Ansible role: it changes only what differs, rebuilds the panel
#      only when its code changed, and never writes a setting the panel owns
#   5. waits for the panel's /readyz; if it does not come back, says so and
#      points at the snapshot
#   6. runs the after-update check (scripts/smoke.sh); on a failure it names
#      the check and points at the snapshot. It never rolls back by itself.
#
# RUN THIS ON THE PROXMOX HOST, as root, from the checkout create-lxc.sh made:
#
#   /home/scripts/homelab/scripts/update-lxc.sh          # what is new on GitHub, what the role would change
#   /home/scripts/homelab/scripts/update-lxc.sh --yes    # update
#
# Downloaded on its own it uses (or makes) the checkout in /home/scripts/homelab:
#   curl -fsSLO https://raw.githubusercontent.com/eiyanproject/homelab/main/scripts/update-lxc.sh
#   bash update-lxc.sh
#
# First install: scripts/create-lxc.sh.
#
# The wiki box (CT 118): update-lxc.sh wiki [--yes] (scripts/update-wiki.sh).
# The wardrobe box (CT 119): update-lxc.sh wardrobe [--yes] (scripts/update-wardrobe.sh).
set -euo pipefail

CTID=117
GUEST=platform
PANEL=${PLATFORM_PANEL_URL:-http://192.168.0.117:8080}
HOMELAB_REPO=${HOMELAB_REPO:-https://github.com/eiyanproject/homelab.git}
HOMELAB_DIR=${HOMELAB_DIR:-/home/scripts/homelab}

main() {
  [[ -f "$(dirname "$0")/lib.sh" ]] || standalone "$@"
  local here root steps
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures
  steps=${HOMELAB_STEPS:-$here}

  # Which box: platform (CT 117, the default), wiki (CT 118, update-wiki.sh) or
  # wardrobe (CT 119, update-wardrobe.sh).
  case "${1:-}" in
    wiki) shift; exec bash "$here/update-wiki.sh" "$@" ;;
    wardrobe) shift; exec bash "$here/update-wardrobe.sh" "$@" ;;
    platform) shift ;;
  esac

  local confirm=no args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      -h|--help) sed -n '2,25p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  local node
  node=$(ct_node "$CTID")
  [[ -n "$node" ]] || die "CT $CTID does not exist - install it with scripts/create-lxc.sh"
  if pvesh get "/nodes/$node/lxc/$CTID/config" --output-format json |
     python3 -c 'import json, sys; sys.exit(str(json.load(sys.stdin).get("unprivileged", 0)) != "1")'; then
    die "CT $CTID is unprivileged, so its panel cannot mount the OMV share - run scripts/create-lxc.sh --recreate --yes (it destroys and remakes CT $CTID)"
  fi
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
      say "after-update check"
      "$steps/smoke.sh" "$PANEL" ||
        die "after-update check failed (the FAIL line above). The update is in place; to go back, use the pct rollback command printed above"
      return 0
    fi
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  die "the panel did not answer $PANEL/readyz within 3 minutes. Look at the Status page or /var/log/messages in CT $CTID; to go back, use the pct rollback command printed above"
}

# Downloaded on its own (curl): make HOMELAB_DIR a checkout and run its copy.
standalone() {
  local name
  name=$(basename "$0")
  command -v git >/dev/null || { echo "installing git"; apt-get update -qq && apt-get install -y -qq git >/dev/null; }
  if [[ -e "$HOMELAB_DIR/.git" ]]; then
    git -C "$HOMELAB_DIR" pull --ff-only -q || { echo "error: could not pull $HOMELAB_DIR (git -C $HOMELAB_DIR status)" >&2; exit 1; }
  else
    echo "making $HOMELAB_DIR a checkout of $HOMELAB_REPO"
    mkdir -p "$HOMELAB_DIR"
    git -C "$HOMELAB_DIR" init -q
    git -C "$HOMELAB_DIR" remote add origin "$HOMELAB_REPO"
    git -C "$HOMELAB_DIR" fetch -q origin main
    git -C "$HOMELAB_DIR" checkout -q -f -B main --track origin/main
  fi
  [[ -f "$HOMELAB_DIR/scripts/$name" ]] || { echo "error: $HOMELAB_DIR has no scripts/$name" >&2; exit 1; }
  HOMELAB_NO_PULL=1 exec bash "$HOMELAB_DIR/scripts/$name" "$@"
}

main "$@"
