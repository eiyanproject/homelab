#!/usr/bin/env bash
# Runs an Ansible playbook against the guests OpenTofu knows about. Check mode
# (--check --diff, nothing changes) unless --yes.
#
# RUN THIS ON THE PROXMOX HOST, in the checkout, after scripts/setup-host.sh.
#
#   scripts/ansible.sh base                      # check every guest, show diffs
#   scripts/ansible.sh base --limit throwaway --yes
#   scripts/ansible.sh platform --yes
#
# The first argument is a playbook in ansible/playbooks/ (without .yml). Other
# arguments go to ansible-playbook as they are. With --yes, every container the
# run targets gets a snapshot pre-ansible-<UTC time> first (the newest 3 are
# kept), and the pct rollback command is printed.
#
# `update` (ansible/playbooks/update.yml) is the exception: it runs each
# system's own update-lxc.sh, which snapshots, and ntfy gets NTFY_URL from the
# secrets file when a system fails its after-update check.
#   scripts/ansible.sh update --yes [-e only=learnbox]
set -euo pipefail

OPT=${HOMELAB_OPT:-/opt/homelab}
KEEP_SNAPSHOTS=3

# snapshot GUESTS_JSON PLAYBOOK HOST...: snapshot each target, keep the newest few.
snapshot() {
  local guests=$1 playbook=$2; shift 2
  local stamp name vmid node old s
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  for name in "$@"; do
    read -r vmid node < <(python3 -c '
import json, sys
raw = json.load(open(sys.argv[1])); g = raw.get("value", raw).get(sys.argv[2])
print(g["vmid"], g["node"]) if g else print("", "")' "$guests" "$name")
    [[ -n "$vmid" ]] || die "$name is not in the OpenTofu output"
    run_on "$node" pct snapshot "$vmid" "pre-ansible-$stamp" --description "before ansible $playbook"
    echo "  CT $vmid ($name): snapshot pre-ansible-$stamp - to undo this run: pct rollback $vmid pre-ansible-$stamp"
    old=$(run_on "$node" pct listsnapshot "$vmid" | { grep -o 'pre-ansible-[0-9TZ]*' || true; } | sort -u | head -n -"$KEEP_SNAPSHOTS")
    for s in $old; do
      run_on "$node" pct delsnapshot "$vmid" "$s"
      echo "  CT $vmid: removed old snapshot $s"
    done
  done
}

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  [[ $# -ge 1 && "$1" != -* ]] || { sed -n '2,16p' "$0"; exit 1; }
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
  [[ -x "$OPT/venv/bin/ansible-playbook" ]] || die "Ansible not installed - run scripts/setup-host.sh --yes"
  [[ "$confirm" == yes ]] && self_pull "$root" "$0" "$playbook" "$@"

  load_secrets
  [[ -n "${TOFU_STATE_PASSPHRASE:-}" ]] || die "TOFU_STATE_PASSPHRASE missing from $HOMELAB_SECRETS"
  export TF_VAR_state_passphrase="$TOFU_STATE_PASSPHRASE" TF_VAR_pve_api_token="${PVE_API_TOKEN:-}"

  say "inventory from the OpenTofu state"
  local work; work=$(mktemp -d "${HOMELAB_RUN:-/run}/homelab-ansible.XXXXXX")
  # shellcheck disable=SC2064 # expand now: the variable is local to main, gone by EXIT
  trap "rm -rf '$work'" EXIT
  (cd "$root/tofu" && tofu init -input=false >/dev/null && tofu output -json guests) > "$work/guests.json"
  pvesh get /cluster/status --output-format json > "$work/cluster.json"
  mkdir -p "$root/ansible/inventory"
  python3 "$here/gen-inventory.py" "$work/guests.json" "$work/cluster.json" > "$root/ansible/inventory/hosts.yml"
  grep -c 'proxmox_vmid' "$root/ansible/inventory/hosts.yml" | xargs -I{} echo "  {} container(s)"

  local mode=(--check --diff)
  [[ "$confirm" == yes ]] && mode=(--diff)
  cd "$root/ansible"
  export ANSIBLE_COLLECTIONS_PATH="$OPT/collections"
  local ap="$OPT/venv/bin/ansible-playbook"
  trust_nodes

  # The update playbook runs each system's own update-lxc.sh, which takes its
  # own snapshot; it targets no container itself.
  if [[ "$confirm" == yes && "$playbook" != update ]]; then
    say "snapshots before applying"
    local targets
    mapfile -t targets < <("$ap" -i inventory/hosts.yml "playbooks/$playbook.yml" --list-hosts "${args[@]}" |
      awk '/hosts \(/ {f = 1; next} f && NF {print $1}')
    [[ ${#targets[@]} -gt 0 ]] || die "the playbook matches no container"
    snapshot "$work/guests.json" "$playbook" "${targets[@]}"
  fi

  say "ansible-playbook $playbook ${mode[*]}"
  "$ap" -i inventory/hosts.yml "playbooks/$playbook.yml" "${mode[@]}" "${args[@]}"
  [[ "$confirm" == yes ]] || { echo; echo "check mode only. re-run with --yes to apply."; }
}

# trust_nodes: Ansible reaches the containers over SSH to their node with
# paramiko, which reads only ~/.ssh/known_hosts and cannot ask "are you sure?".
# Add each cluster node's key there once (they are on the LAN).
trust_nodes() {
  command -v ssh-keyscan >/dev/null || return 0
  install -d -m 700 "$HOME/.ssh"
  local ip
  for ip in $(pvesh get /cluster/status --output-format json | python3 -c '
import json, sys
print(" ".join(n["ip"] for n in json.load(sys.stdin) if n.get("type") == "node" and n.get("ip")))'); do
    ssh-keygen -F "$ip" >/dev/null 2>&1 && continue
    ssh-keyscan -t ed25519 "$ip" 2>/dev/null >> "$HOME/.ssh/known_hosts" || true
    echo "  trusted node $ip's SSH key"
  done
}

main "$@"
