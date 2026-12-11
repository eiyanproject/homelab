#!/usr/bin/env bash
# Runs OpenTofu against the cluster: prints the plan and changes nothing until
# --yes. Every plan goes through scripts/plan-guard.py, which refuses one that
# would destroy or replace a guest. After an apply, the encrypted state is
# committed and pushed to this repo.
#
# RUN THIS ON THE PROXMOX HOST, in the checkout (/home/scripts/homelab), after
# scripts/setup-host.sh.
#
#   scripts/tofu.sh                         # plan only
#   scripts/tofu.sh --yes                   # plan, guard, apply, commit the state
#   scripts/tofu.sh -var throwaway=true     # plan with the HOME-10 test guest
#   scripts/tofu.sh --target 'module.guest["runner"]' --yes
#   scripts/tofu.sh --forget 'module.guest["platform"]' --yes
#
# --forget drops a guest from the state without touching it on the cluster
# (tofu state rm), then commits the state: for a guest that is now made
# another way (tofu/host-guests.tf). Nothing is planned or applied.
#
# Other arguments go to `tofu plan` as they are.
set -euo pipefail

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  local confirm=no plan_args=() forget=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --target) plan_args+=("-target=$2"); shift 2 ;;
      --forget) forget=$2; shift 2 ;;
      -h|--help) sed -n '2,22p' "$0"; exit 0 ;;
      *) plan_args+=("$1"); shift ;;
    esac
  done

  require_pve_host
  command -v tofu >/dev/null || die "tofu not installed - run scripts/setup-host.sh first"
  [[ "$confirm" == yes ]] && self_pull "$root" "$0" "$@"

  load_secrets
  [[ -n "${PVE_API_TOKEN:-}" ]] || die "PVE_API_TOKEN missing from $HOMELAB_SECRETS - run scripts/setup-host.sh --yes"
  [[ -n "${TOFU_STATE_PASSPHRASE:-}" ]] || die "TOFU_STATE_PASSPHRASE missing from $HOMELAB_SECRETS - run scripts/setup-host.sh --yes"
  [[ -f "$root/tofu/site.auto.tfvars" ]] || die "tofu/site.auto.tfvars missing - run scripts/setup-host.sh --yes"
  export TF_VAR_pve_api_token="$PVE_API_TOKEN" TF_VAR_state_passphrase="$TOFU_STATE_PASSPHRASE"
  export TF_PLUGIN_CACHE_DIR=/opt/homelab/plugin-cache TF_IN_AUTOMATION=1
  mkdir -p "$TF_PLUGIN_CACHE_DIR"

  local work plan
  work=$(mktemp -d /run/homelab-tofu.XXXXXX)
  # shellcheck disable=SC2064 # expand now: the variable is local to main, gone by EXIT
  trap "rm -rf '$work'" EXIT
  plan="$work/plan.bin"

  cd "$root/tofu"
  tofu init -input=false -upgrade >/dev/null || tofu init -input=false -upgrade   # the newest provider

  if [[ -n "$forget" ]]; then
    # a module instance shows in the list as its resources: <addr>.<resource>
    if ! tofu state list 2>/dev/null | awk -v a="$forget" '$0 == a || index($0, a ".") == 1 {f = 1} END {exit !f}'; then
      echo "$forget is not in the state - nothing to forget"; exit 0
    fi
    if [[ "$confirm" != yes ]]; then
      echo "would forget $forget (the guest itself is not touched). Re-run with --yes."; exit 0
    fi
    say "forgetting $forget (the guest is not touched)"
    tofu state rm -backup=- "$forget"
    commit_state "$root" "forget $forget"
    exit 0
  fi

  say "plan"
  tofu plan -input=false -out="$plan" "${plan_args[@]}"

  say "guard"
  tofu show -json "$plan" | python3 "$here/plan-guard.py" || die "the plan guard refused this plan - nothing was applied"
  tofu show -json "$plan" | python3 "$here/plan-changes.py"

  if [[ "$confirm" != yes ]]; then
    echo; echo "plan only. re-run with --yes to apply."; exit 0
  fi

  say "checking new guests' CTIDs and addresses are free"
  tofu show -json "$plan" | python3 "$here/new-guests.py" | while read -r ctid node ip host; do
    local owner
    owner=$(pvesh get /cluster/resources --type vm --output-format json | python3 -c '
import json, sys
for g in json.load(sys.stdin):
    if str(g.get("vmid")) == sys.argv[1]:
        print(g.get("name", "?"), "on", g.get("node", "?"))' "$ctid")
    [[ -z "$owner" ]] || die "CTID $ctid ($host) is already used by $owner - change it in tofu/guests.tf"
    if ping -c1 -W1 "$ip" >/dev/null 2>&1; then die "$ip ($host) already answers ping - change the CTID in tofu/guests.tf"; fi
    echo "  CT $ctid $host on $node at $ip: free"
  done

  say "apply"
  tofu apply -input=false "$plan"

  commit_state "$root" "apply"
}

# commit_state ROOT WHAT: commit and push the encrypted state.
commit_state() {
  say "committing the encrypted state"
  cd "$1"
  git add tofu/state
  if git diff --cached --quiet; then
    echo "state unchanged"
  else
    git -c user.name="homelab host $(hostname)" -c user.email="homelab@$(hostname).invalid" \
      commit -q -m "tofu state: $2 on $(hostname) $(date -u +%FT%TZ)"
    git push -q origin HEAD || warn "could not push the state - push it before anyone else applies: git -C $1 push"
    echo "pushed $(git rev-parse --short HEAD)"
  fi
}

main "$@"
