#!/usr/bin/env bash
# Creates and sets up the wardrobe box: CT 119 on eiyan, the wardrobe app and
# its tagger in Docker (docs/WARDROBE.md). One command for the whole install:
# pct makes the CT, Ansible installs it. Each step is skipped when it is
# already done, so after a failure run it again and it carries on.
#
# RUN THIS ON THE PROXMOX HOST, as root:
#
#   /home/scripts/homelab/scripts/create-lxc.sh wardrobe          # what is done and what it would do
#   /home/scripts/homelab/scripts/create-lxc.sh wardrobe --yes    # do the missing steps
#
# (create-lxc.sh wardrobe hands over to this script.)
#
# Steps:
#   0 push access    a deploy key, so the OpenTofu state can be pushed
#   1 host tools     scripts/setup-host.sh (OpenTofu, Ansible, Proxmox token)
#   2 the CT         pct create: unprivileged, nesting + keyctl (only root@pam may
#                    set keyctl, so not OpenTofu; tofu/host-guests.tf lists it).
#                    Refused if CT 119 or its address is taken, or eiyan is short
#                    of memory or disk, or the images are not public yet
#   3 install        scripts/ansible.sh wardrobe (a snapshot first), then the app answers
#
# No firewall rules yet: security is postponed by the owner (docs/WARDROBE.md).
#
# Updating later: scripts/update-lxc.sh wardrobe.
set -euo pipefail

CTID=119
GUEST=wardrobe
NEW_NODE=eiyan
IP=192.168.0.119
ROOTFS=local-lvm
NEED_GB=2            # measured: the vault's Wardrobe/Sizing note
NEED_MEM_MB=1500     # available on the node before the CT is made
APP=${WARDROBE_URL:-http://192.168.0.119:8080}
OPT=${HOMELAB_OPT:-/opt/homelab}

main() {
  local here root steps
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures
  steps=${HOMELAB_STEPS:-$here}   # tests point this at stand-ins

  local confirm=no args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      -h|--help) sed -n '2,27p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1
  load_secrets

  # ---- what is there (read-only) ----
  local push=no tools=no node installed=no free_gb="" free_mb="" name
  if command -v tofu >/dev/null && [[ -x "$OPT/venv/bin/ansible-playbook" ]] &&
     has_secret PVE_API_TOKEN && has_secret TOFU_STATE_PASSPHRASE &&
     grep -qs '^alpine_template' "$root/tofu/site.auto.tfvars"; then tools=yes; fi
  can_push "$root" && push=yes
  node=$(ct_node "$CTID")
  if [[ -n "$node" ]]; then
    name=$(ct_conf "$node" hostname)
    [[ "$name" == "$GUEST" ]] || die "CT $CTID is already ${name:-another guest} on $node - nothing was changed"
    run_on "$node" pct exec "$CTID" -- test -s /opt/wardrobe/current 2>/dev/null && installed=yes
  else
    free_gb=$(storage_free_gb "$NEW_NODE" "$ROOTFS")
    # shellcheck disable=SC2016 # awk fields, not shell variables
    free_mb=$(($(run_on "$NEW_NODE" awk '/^MemAvailable:/ {print $2}' /proc/meminfo) / 1024))
    ! ping -c 1 -W 1 "$IP" >/dev/null 2>&1 || die "$IP already answers, so another device has it - nothing was changed"
    [[ "$free_mb" -ge "$NEED_MEM_MB" ]] || die "$NEW_NODE has $free_mb MB of memory available; CT $CTID needs $NEED_MEM_MB"
    [[ -z "$free_gb" || "$free_gb" -ge "$NEED_GB" ]] || die "$ROOTFS on $NEW_NODE has $free_gb GB free; CT $CTID needs $NEED_GB"
    local i
    for i in app tagger; do
      published "$i" || die "ghcr.io does not give out wardrobe-$i:latest. Two causes: the wardrobe repo's checks are not green yet, or the package is private. Then open https://github.com/users/eiyanproject/packages/container/wardrobe-$i/settings, Change visibility, Public"
    done
  fi

  echo
  echo "  wardrobe box: CT $CTID ($GUEST) on ${node:-$NEW_NODE}, $APP"
  echo
  row "0 push access (OpenTofu state)" "$push" "makes a deploy key; you add it in GitHub"
  row "1 host tools" "$tools" "setup-host.sh"
  if [[ -n "$node" ]]; then row "2 CT $CTID" yes ""
  else row "2 CT $CTID" no "pct create on $NEW_NODE: $NEED_GB GB disk (${free_gb:-?} free), 768 MB memory ($free_mb available)"; fi
  row "3 installed" "$installed" "ansible.sh wardrobe --yes (runs every time: snapshot, then only what changed)"

  if [[ $confirm != yes ]]; then
    if [[ $tools == no ]]; then
      say "the host tools step would do this:"
      "$steps/setup-host.sh"
    fi
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  if [[ $push == no ]]; then
    say "0/3 push access"
    setup_deploy_key "$root"
  fi

  if [[ $tools == no ]]; then
    say "1/3 host tools"
    "$steps/setup-host.sh" --yes
    load_secrets
  fi

  if [[ -z "$node" ]]; then
    say "2/3 the CT"
    make_ct "$root"
    node=$NEW_NODE
  else
    ensure_features "$node"
  fi
  # tofu output (the Ansible inventory) lists host-guests.tf entries only
  # after an apply; a refresh-only one touches no guest.
  "$steps/tofu.sh" -refresh-only --yes
  grep -q running <<<"$(run_on "$node" pct status "$CTID")" || run_on "$node" pct start "$CTID"
  wait_network "$node"

  say "3/3 install"
  "$steps/ansible.sh" "$GUEST" --yes
  wait_for "the app ($APP/readyz)" 180 curl -fsS -m 3 -o /dev/null "$APP/readyz"

  say "done - the wardrobe box is up: $APP"
  cat <<NEXT

  Still by hand (docs/WARDROBE.md):
    - GlitchTip: make the project "wardrobe", then on $node
        pct exec $CTID -- /opt/wardrobe/deploy.sh dsn
      and paste its DSN (it is not shown).
    - Monitoring: register-service.sh for both mon LXCs, target $IP:8080.
NEXT
}

# published IMAGE: its newest version can be read without a login, as CT 119 will.
published() {
  local repo=eiyanproject/wardrobe-$1 token
  token=$(curl -fsS -m 10 "https://ghcr.io/token?scope=repository:$repo:pull" 2>/dev/null |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["token"])' 2>/dev/null) || return 1
  curl -fsS -m 10 -o /dev/null -H "Authorization: Bearer $token" \
    -H "Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json" \
    "https://ghcr.io/v2/$repo/manifests/latest" 2>/dev/null
}

# make_ct ROOT: CT 119 the way modules/lxc makes a guest, plus keyctl
# (root@pam only), not started yet.
make_ct() {
  local tfvars="$1/tofu/site.auto.tfvars" template gateway prefix
  template=$(tfvar "$tfvars" alpine_template)
  gateway=$(tfvar "$tfvars" gateway)
  prefix=$(tfvar "$tfvars" lan_prefix)
  [[ -n "$template" && -n "$gateway" ]] || die "$tfvars has no alpine_template or gateway - run scripts/setup-host.sh --yes"
  run_on "$NEW_NODE" pct create "$CTID" "$template" --hostname "$GUEST" --ostype alpine \
    --unprivileged 1 --features nesting=1,keyctl=1 \
    --cores 2 --memory 768 --swap 256 --rootfs "$ROOTFS:$NEED_GB" \
    --net0 "name=eth0,bridge=vmbr0,ip=$IP/${prefix:-24},gw=$gateway" \
    --onboot 1 --tags "wardrobe;monitoring;host-script" \
    --description "The wardrobe box. Made by scripts/create-wardrobe.sh (eiyanproject/homelab), not OpenTofu."
}

# ensure_features NODE: nesting and keyctl, set again if someone dropped them.
ensure_features() {
  local f
  f=$(ct_conf "$1" features)
  if [[ ",$f," != *",nesting=1,"* || ",$f," != *",keyctl=1,"* ]]; then
    warn "CT $CTID features were '$f' - setting nesting=1,keyctl=1 and restarting it"
    run_on "$1" pct set "$CTID" --features nesting=1,keyctl=1
    run_on "$1" pct reboot "$CTID"
  fi
}

# ct_conf NODE KEY: one key of the CT's config ("" if not set).
ct_conf() {
  pvesh get "/nodes/$1/lxc/$CTID/config" --output-format json |
    python3 -c 'import json, sys; print(json.load(sys.stdin).get(sys.argv[1], ""))' "$2"
}

# tfvar FILE NAME: a value from site.auto.tfvars, without quotes.
tfvar() {
  sed -nE "s/^$2 *= *\"?([^\"]*)\"?.*/\1/p" "$1" 2>/dev/null | head -n 1 | tr -d ' '
}

# wait_network NODE: the CT can reach the Alpine mirror (what the install needs).
wait_network() {
  local i
  for ((i = 0; i < 90; i += 5)); do
    run_on "$1" pct exec "$CTID" -- wget -q -T 5 -O /dev/null http://dl-cdn.alpinelinux.org/alpine/ >/dev/null 2>&1 && return 0
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  echo "  CT $CTID can't reach dl-cdn.alpinelinux.org. What it has:"
  run_on "$1" pct exec "$CTID" -- sh -c 'ip -4 addr show eth0; ip -4 route; cat /etc/resolv.conf' 2>&1 | sed 's/^/    /' || true
  die "CT $CTID has no network - run this script again once it has"
}

# row LABEL yes|no WHAT: one line of the plan.
row() {
  if [[ $2 == yes ]]; then printf '  %-38s done\n' "$1"
  else printf '  %-38s TO DO  %s\n' "$1" "$3"; fi
}

storage_free_gb() {
  pvesh get "/nodes/$1/storage/$2/status" --output-format json 2>/dev/null |
    python3 -c 'import json, sys; print(int(json.load(sys.stdin).get("avail", 0)) // 1024**3)' || true
}

main "$@"
