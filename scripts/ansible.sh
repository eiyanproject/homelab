#!/usr/bin/env bash
# Runs an Ansible playbook against the guests OpenTofu knows about. Check mode
# (--check --diff, nothing changes) unless --yes.
#
# RUN THIS ON THE PROXMOX HOST, in the checkout, after scripts/setup-host.sh.
#
#   scripts/ansible.sh base                      # check every guest, show diffs
#   scripts/ansible.sh base --limit throwaway --yes
#   scripts/ansible.sh runner --yes
#   scripts/ansible.sh glitchtip --yes
#
# The first argument is a playbook in ansible/playbooks/ (without .yml). Other
# arguments go to ansible-playbook as they are.
set -euo pipefail

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  [[ $# -ge 1 && "$1" != -* ]] || { sed -n '2,13p' "$0"; exit 1; }
  local playbook=$1; shift
  [[ -f "$root/ansible/playbooks/$playbook.yml" ]] || die "no playbook ansible/playbooks/$playbook.yml"

  local confirm=no args=()
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      *) args+=("$1"); shift ;;
    esac
  done
  require_pve_host
  [[ -x /opt/homelab/venv/bin/ansible-playbook ]] || die "Ansible not installed - run scripts/setup-host.sh --yes"
  [[ "$confirm" == yes ]] && self_pull "$root" "$0" "$playbook" "$@"

  load_secrets
  [[ -n "${TOFU_STATE_PASSPHRASE:-}" ]] || die "TOFU_STATE_PASSPHRASE missing from $HOMELAB_SECRETS"
  export TF_VAR_state_passphrase="$TOFU_STATE_PASSPHRASE" TF_VAR_pve_api_token="${PVE_API_TOKEN:-}"

  say "inventory from the OpenTofu state"
  local work; work=$(mktemp -d /run/homelab-ansible.XXXXXX)
  trap 'rm -rf "$work"' EXIT
  (cd "$root/tofu" && tofu init -input=false -lockfile=readonly >/dev/null && tofu output -json guests) > "$work/guests.json"
  pvesh get /cluster/status --output-format json > "$work/cluster.json"
  mkdir -p "$root/ansible/inventory"
  python3 "$here/gen-inventory.py" "$work/guests.json" "$work/cluster.json" > "$root/ansible/inventory/hosts.yml"
  grep -c 'proxmox_vmid' "$root/ansible/inventory/hosts.yml" | xargs -I{} echo "  {} container(s)"

  local mode=(--check --diff)
  [[ "$confirm" == yes ]] && mode=(--diff)
  say "ansible-playbook $playbook ${mode[*]}"
  cd "$root/ansible"
  ANSIBLE_COLLECTIONS_PATH=/opt/homelab/collections \
    /opt/homelab/venv/bin/ansible-playbook -i inventory/hosts.yml "playbooks/$playbook.yml" "${mode[@]}" "${args[@]}"
  [[ "$confirm" == yes ]] || { echo; echo "check mode only. re-run with --yes to apply."; }
}

main "$@"
