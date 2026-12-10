#!/usr/bin/env bash
# One-time (and re-runnable) setup of the Proxmox host that runs OpenTofu and
# Ansible for the lab. Prints the plan and changes nothing until --yes. Each
# step is skipped when already done.
#
#   1. OpenTofu, the newest release, checked against its SHA256SUMS
#   2. Ansible in /opt/homelab/venv, the newest, with the newest collections
#      in ansible/requirements.yml (upgraded on every --yes run)
#   3. Proxmox user homelab-tofu@pve, role HomelabTofu, API token "tofu";
#      its secret goes to /etc/homelab/secrets.env (mode 600), never to git
#   4. The state passphrase (HOME-2), generated into the same file
#   5. tofu/site.auto.tfvars (API address, gateway, Debian and Alpine
#      templates), and the templates downloaded on every node
#
# RUN THIS ON THE PROXMOX HOST, in the checkout (see docs/SETUP.md):
#   scripts/setup-host.sh          # plan only
#   scripts/setup-host.sh --yes    # do it
set -euo pipefail

VENV=/opt/homelab/venv
GATEWAY=${GATEWAY:-192.168.0.1}
TEMPLATE_PATTERN='debian-13-standard_.*_amd64\.tar\.zst'
# Alpine for the platform box: the newest one offered.
ALPINE_PATTERN='alpine-3\.[0-9]+-default_[0-9]+_amd64\.tar\.xz'

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  local confirm=no
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      -h|--help) sed -n '2,18p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ "$confirm" == yes ]] && self_pull "$root" "$0" "$@"

  # ---- what is there (read-only) ----
  local node node_ip have_tofu have_ansible user_ok role_ok token_ok
  node=$(hostname)
  node_ip=$(pvesh get /cluster/status --output-format json | python3 -c '
import json, sys
for n in json.load(sys.stdin):
    if n.get("type") == "node" and n.get("local"):
        print(n.get("ip", ""))')
  [[ -n "$node_ip" ]] || die "could not read this node's address from pvesh get /cluster/status"

  have_tofu=$(tofu version 2>/dev/null | head -1 | awk '{print $2}' || true)
  TOFU_VERSION=$(curl -fsS -m 15 https://api.github.com/repos/opentofu/opentofu/releases/latest |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["tag_name"].lstrip("v"))') ||
    die "could not look up the newest OpenTofu release on GitHub"
  have_ansible=$("$VENV/bin/ansible" --version 2>/dev/null | head -1 | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' || true)
  grep -q '"userid":"homelab-tofu@pve"' <<<"$(pveum user list --output-format json)" && user_ok=yes || user_ok=no
  grep -q '"roleid":"HomelabTofu"' <<<"$(pveum role list --output-format json)" && role_ok=yes || role_ok=no
  token_ok=no
  if [[ $user_ok == yes ]] && grep -q '"tokenid":"tofu"' <<<"$(pveum user token list homelab-tofu@pve --output-format json)"; then token_ok=yes; fi

  local template
  template=$(pveam available --section system 2>/dev/null | awk '{print $2}' | grep -E "^${TEMPLATE_PATTERN}$" | sort -V | tail -1 || true)
  if [[ -f "$root/tofu/site.auto.tfvars" ]]; then
    template=$(sed -nE 's/^debian_template *= *"local:vztmpl\/(.*)"/\1/p' "$root/tofu/site.auto.tfvars")
  fi
  [[ -n "$template" ]] || die "no Debian 13 template offered by pveam - run pveam update"
  local alpine
  alpine=$(pveam available --section system 2>/dev/null | awk '{print $2}' | grep -E "^${ALPINE_PATTERN}$" | sort -V | tail -1 || true)
  if [[ -f "$root/tofu/site.auto.tfvars" ]] && grep -q '^alpine_template' "$root/tofu/site.auto.tfvars"; then
    alpine=$(sed -nE 's/^alpine_template *= *"local:vztmpl\/(.*)"/\1/p' "$root/tofu/site.auto.tfvars")
  fi
  [[ -n "$alpine" ]] || die "no Alpine template offered by pveam - run pveam update"

  local nodes
  nodes=$(pvesh get /nodes --output-format json | python3 -c 'import json,sys; print(" ".join(sorted(n["node"] for n in json.load(sys.stdin) if n.get("status") == "online")))')

  echo
  echo "  node        $node ($node_ip)"
  echo "  OpenTofu    ${have_tofu:-none} -> v$TOFU_VERSION"
  echo "  Ansible     ${have_ansible:-none} -> the newest ansible-core in $VENV"
  echo "  PVE user    homelab-tofu@pve: $user_ok, role HomelabTofu: $role_ok, token tofu: $token_ok"
  echo "  secrets     $HOMELAB_SECRETS: PVE_API_TOKEN $(has_secret PVE_API_TOKEN && echo set || echo 'to create'), TOFU_STATE_PASSPHRASE $(has_secret TOFU_STATE_PASSPHRASE && echo set || echo 'to create')"
  echo "  templates   $template, $alpine on: $nodes"
  echo "  tfvars      tofu/site.auto.tfvars $( [[ -f "$root/tofu/site.auto.tfvars" ]] && echo 'present - kept' || echo 'to write and commit')"

  if [[ "$confirm" != yes ]]; then echo; echo "plan only. re-run with --yes to apply."; exit 0; fi

  # ---- 1. OpenTofu ----
  if [[ "$have_tofu" != "v$TOFU_VERSION" ]]; then
    say "installing OpenTofu $TOFU_VERSION"
    local dir url sum
    dir=$(mktemp -d)
    url="https://github.com/opentofu/opentofu/releases/download/v${TOFU_VERSION}"
    curl -fsSL -o "$dir/tofu_${TOFU_VERSION}_amd64.deb" "$url/tofu_${TOFU_VERSION}_amd64.deb"
    curl -fsSL -o "$dir/SHA256SUMS" "$url/tofu_${TOFU_VERSION}_SHA256SUMS"
    sum=$(grep " tofu_${TOFU_VERSION}_amd64.deb\$" "$dir/SHA256SUMS" | awk '{print $1}')
    [[ -n "$sum" ]] || die "the OpenTofu release lists no checksum for its .deb"
    echo "$sum  $dir/tofu_${TOFU_VERSION}_amd64.deb" | sha256sum -c --quiet - || die "OpenTofu download failed its checksum"
    dpkg -i "$dir/tofu_${TOFU_VERSION}_amd64.deb" >/dev/null
    rm -rf "$dir"
  fi

  # ---- 2. Ansible ----
  say "the newest ansible-core and paramiko"
  if [[ ! -x "$VENV/bin/pip" ]]; then
    command -v python3 >/dev/null || apt-get install -y -qq python3
    python3 -c 'import venv, ensurepip' 2>/dev/null || apt-get install -y -qq python3-venv >/dev/null
    python3 -m venv "$VENV"
  fi
  "$VENV/bin/pip" install -q --upgrade pip ansible-core paramiko
  say "the newest Ansible collections"
  "$VENV/bin/ansible-galaxy" collection install --upgrade -r "$root/ansible/requirements.yml" -p /opt/homelab/collections >/dev/null
  echo "  installed to /opt/homelab/collections"

  # ---- 3. Proxmox user, role, token ----
  local privs
  privs=$(python3 "$here/pve-privs.py")
  if [[ $role_ok == yes ]]; then
    pveum role modify HomelabTofu --privs "$privs"
  else
    say "creating role HomelabTofu"; pveum role add HomelabTofu --privs "$privs"
  fi
  if [[ $user_ok == no ]]; then
    say "creating user homelab-tofu@pve"
    pveum user add homelab-tofu@pve --comment "OpenTofu (eiyanproject/homelab)"
  fi
  # A privilege-separated token gets the intersection of its own and its
  # user's rights, so both need the role (command-center found this the hard way).
  pveum acl modify / --users homelab-tofu@pve --roles HomelabTofu
  if [[ $token_ok == no ]] || ! has_secret PVE_API_TOKEN; then
    [[ $token_ok == yes ]] && pveum user token remove homelab-tofu@pve tofu
    say "creating API token homelab-tofu@pve!tofu"
    local secret
    secret=$(pveum user token add homelab-tofu@pve tofu --privsep 1 --comment "OpenTofu" --output-format json \
      | python3 -c 'import json,sys; print(json.load(sys.stdin)["value"])')
    set_secret PVE_API_TOKEN "homelab-tofu@pve!tofu=$secret"
    echo "  secret written to $HOMELAB_SECRETS"
  fi
  pveum acl modify / --tokens 'homelab-tofu@pve!tofu' --roles HomelabTofu

  # ---- 4. state passphrase ----
  if ! has_secret TOFU_STATE_PASSPHRASE; then
    say "generating the state passphrase"
    set_secret TOFU_STATE_PASSPHRASE "$(openssl rand -base64 33 | tr -d '\n')"
    echo "  written to $HOMELAB_SECRETS. Keep a copy in your password manager:"
    echo "  without it the committed state cannot be read (re-import is the way back)."
  fi

  # ---- 5. template and tfvars ----
  local n t
  for n in $nodes; do
    for t in "$template" "$alpine"; do
      if grep -q "$t" <<<"$(pvesh get "/nodes/$n/storage/local/content" --content vztmpl --output-format json)"; then
        echo "  $t present on $n"
      else
        say "downloading $t on $n"
        pvesh create "/nodes/$n/aplinfo" --storage local --template "$t" >/dev/null
      fi
    done
  done
  if [[ ! -f "$root/tofu/site.auto.tfvars" ]]; then
    cat > "$root/tofu/site.auto.tfvars" <<TFVARS
# Written by scripts/setup-host.sh on $node. Not secret; committed.
pve_endpoint    = "https://${node_ip}:8006/"
gateway         = "${GATEWAY}"
debian_template = "local:vztmpl/${template}"
alpine_template = "local:vztmpl/${alpine}"
TFVARS
    git -C "$root" add tofu/site.auto.tfvars
    git -C "$root" -c user.name="homelab host $node" -c user.email="homelab@$node.invalid" \
      commit -q -m "tofu: site settings from $node"
    git -C "$root" push -q origin HEAD || warn "could not push - git -C $root push"
  elif ! grep -q '^alpine_template' "$root/tofu/site.auto.tfvars"; then
    printf 'alpine_template = "local:vztmpl/%s"\n' "$alpine" >> "$root/tofu/site.auto.tfvars"
    git -C "$root" add tofu/site.auto.tfvars
    git -C "$root" -c user.name="homelab host $node" -c user.email="homelab@$node.invalid" \
      commit -q -m "tofu: Alpine template from $node"
    git -C "$root" push -q origin HEAD || warn "could not push - git -C $root push"
  fi

  say "done"
  echo "  next: scripts/tofu.sh   (plan only)"
}

main "$@"
