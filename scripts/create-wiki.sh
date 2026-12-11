#!/usr/bin/env bash
# Creates and sets up the wiki box: CT 118 on eiyan, Outline + Postgres +
# Valkey + Syncthing in Docker and wiki-sync on :8090 (docs/WIKI.md). One
# command for the whole install: pct makes the CT, Ansible installs it.
# Each step is skipped when it is already done, so after a failure run it
# again and it carries on from where it stopped.
#
# RUN THIS ON THE PROXMOX HOST, as root:
#
#   /home/scripts/homelab/scripts/create-lxc.sh wiki          # what is done and what it would do
#   /home/scripts/homelab/scripts/create-lxc.sh wiki --yes    # do the missing steps
#
# (create-lxc.sh wiki hands over to this script.)
#
# Steps:
#   0 push access    a deploy key, so the OpenTofu state can be pushed
#   1 host tools     scripts/setup-host.sh (OpenTofu, Ansible, Proxmox token)
#   2 the CT         pct create: unprivileged, nesting + keyctl (only root@pam may
#                    set keyctl, so not OpenTofu; tofu/host-guests.tf lists it),
#                    the CT firewall, then a refresh-only OpenTofu apply so the
#                    inventory lists it
#   3 install        scripts/ansible.sh wiki (a snapshot first), then wiki-sync answers
#   4 vaults         scripts/wiki-pair.sh --install-timer: pairs the wiki's Syncthing
#                    with the hub (CT 107) and shares every hub folder with it,
#                    now and every 15 minutes (asks once for the hub's API key)
#
# By hand afterwards (docs/WIKI.md): later, Cloudflare Access as Outline's
# login and the Outline API key.
#
# Updating later: scripts/update-lxc.sh wiki.
set -euo pipefail

CTID=118
GUEST=wiki
NEW_NODE=eiyan       # tofu/guests.tf
IP=192.168.0.118
ROOTFS=local-lvm
NEED_GB=6
SYNC=${WIKI_SYNC_URL:-http://192.168.0.118:8090}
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
      -h|--help) sed -n '2,30p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1
  load_secrets

  # ---- what is there (read-only) ----
  local push=no tools=no node installed=no key=no paired=no free_gb=""
  if command -v tofu >/dev/null && [[ -x "$OPT/venv/bin/ansible-playbook" ]] &&
     has_secret PVE_API_TOKEN && has_secret TOFU_STATE_PASSPHRASE &&
     grep -qs '^alpine_template' "$root/tofu/site.auto.tfvars"; then tools=yes; fi
  can_push "$root" && push=yes
  systemctl is-enabled homelab-wiki-pair.timer >/dev/null 2>&1 && paired=yes
  node=$(ct_node "$CTID")
  if [[ -n "$node" ]]; then
    run_on "$node" pct exec "$CTID" -- test -x /usr/local/bin/wiki-sync 2>/dev/null && installed=yes
    [[ $installed == yes ]] && run_on "$node" pct exec "$CTID" -- test -s /etc/wiki-sync/api-key 2>/dev/null && key=yes
  else
    free_gb=$(storage_free_gb "$NEW_NODE" "$ROOTFS")
  fi

  echo
  echo "  wiki box: CT $CTID ($GUEST) on ${node:-$NEW_NODE} at $IP, wiki-sync $SYNC"
  echo
  row "0 push access (OpenTofu state)" "$push" "makes a deploy key; you add it in GitHub"
  row "1 host tools" "$tools" "setup-host.sh"
  if [[ -n "$node" ]]; then row "2 CT $CTID" yes ""
  else row "2 CT $CTID" no "pct create on $NEW_NODE (${free_gb:-?} GB free on $ROOTFS, needs $NEED_GB)"; fi
  row "3 installed" "$installed" "ansible.sh wiki --yes (runs every time: snapshot, then only what changed)"
  row "4 vaults from the hub (every 15 min)" "$paired" "wiki-pair.sh --install-timer$(has_secret HUB_SYNCTHING_API_KEY || echo "; asks for CT 107's Syncthing API key")"
  row "  Outline API key (later)" "$key" "after Cloudflare: sign in, Settings -> API, then wiki-sync setkey (docs/WIKI.md)"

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
    say "0/4 push access"
    setup_deploy_key "$root"
  fi

  if [[ $tools == no ]]; then
    say "1/4 host tools"
    "$steps/setup-host.sh" --yes
    load_secrets
  fi

  if [[ -z "$node" ]]; then
    say "2/4 the CT"
    [[ -z "$free_gb" || "$free_gb" -ge "$NEED_GB" ]] ||
      die "$ROOTFS on $NEW_NODE has $free_gb GB free; CT $CTID needs $NEED_GB"
    # An earlier OpenTofu attempt (before 2026-12-12) may have left it in the state.
    "$steps/tofu.sh" --forget "module.guest[\"$GUEST\"]" --yes
    make_ct "$root"
    node=$NEW_NODE
  else
    ensure_features "$node"
  fi
  ensure_firewall "$node"
  # tofu output (the Ansible inventory) lists host-guests.tf entries only
  # after an apply; a refresh-only one touches no guest.
  "$steps/tofu.sh" -refresh-only --yes
  grep -q running <<<"$(run_on "$node" pct status "$CTID")" || run_on "$node" pct start "$CTID"
  wait_network "$node"

  say "3/4 install"
  "$steps/ansible.sh" "$GUEST" --yes
  wait_for "wiki-sync ($SYNC/healthz)" 180 curl -fsS -m 3 -o /dev/null "$SYNC/healthz"

  if [[ $paired == no ]]; then
    say "4/4 vaults from the hub"
    if ! has_secret HUB_SYNCTHING_API_KEY; then
      echo "  CT 107's Syncthing API key: its GUI (http://192.168.0.36:8384) ->"
      echo "  Actions -> Settings -> General -> API Key. Kept in $HOMELAB_SECRETS only."
      ask_secret HUB_SYNCTHING_API_KEY "hub Syncthing API key"
      load_secrets
    fi
    "$steps/wiki-pair.sh" --install-timer --yes
  fi

  say "done - the wiki box is up: wiki-sync $SYNC, Outline http://$IP:3000, Syncthing http://$IP:8384"
  cat <<NEXT

  Still by hand (docs/WIKI.md):
    - Syncthing (http://$IP:8384): set a GUI password.
    - Later, Cloudflare: the Access apps, the tunnel route and the OCI Caddy
      block, then the OIDC settings, the first sign-in and the Outline API
      key (wiki-sync setkey). Until then wiki-sync waits and /readyz says so.
    - Register wiki-sync (:8090) on both mon LXCs (register-service.sh).
    - Claude's dev key: pct exec $CTID -- /usr/local/bin/wiki-sync devkey (on $node), into
      homelab/.dev-wiki-key on the PC.
NEXT
}

# make_ct ROOT: CT 118 the way modules/lxc makes a guest, plus keyctl
# (root@pam only), not started yet.
make_ct() {
  local tfvars="$1/tofu/site.auto.tfvars" template gateway prefix
  template=$(tfvar "$tfvars" alpine_template)
  gateway=$(tfvar "$tfvars" gateway)
  prefix=$(tfvar "$tfvars" lan_prefix)
  [[ -n "$template" && -n "$gateway" ]] || die "$tfvars has no alpine_template or gateway - run scripts/setup-host.sh --yes"
  run_on "$NEW_NODE" pct create "$CTID" "$template" --hostname "$GUEST" --ostype alpine \
    --unprivileged 1 --features nesting=1,keyctl=1 \
    --cores 2 --memory 1536 --swap 512 --rootfs "$ROOTFS:$NEED_GB" \
    --net0 "name=eth0,bridge=vmbr0,firewall=1,ip=$IP/${prefix:-24},gw=$gateway" \
    --onboot 1 --tags "wiki;monitoring;host-script" \
    --description "The wiki box. Made by scripts/create-wiki.sh (eiyanproject/homelab), not OpenTofu."
}

# ensure_features NODE: nesting and keyctl, set again if someone dropped them.
ensure_features() {
  local f
  f=$(pvesh get "/nodes/$1/lxc/$CTID/config" --output-format json |
    python3 -c 'import json, sys; print(json.load(sys.stdin).get("features", ""))')
  if [[ ",$f," != *",nesting=1,"* || ",$f," != *",keyctl=1,"* ]]; then
    warn "CT $CTID features were '$f' - setting nesting=1,keyctl=1 and restarting it"
    run_on "$1" pct set "$CTID" --features nesting=1,keyctl=1
    run_on "$1" pct reboot "$CTID"
  fi
}

# ensure_firewall NODE: inbound only Outline, wiki-sync and Syncthing, from
# the LAN; rules already there are not added twice.
ensure_firewall() {
  local fw="/nodes/$1/lxc/$CTID/firewall" have port comment rule
  have=$(pvesh get "$fw/rules" --output-format json 2>/dev/null |
    python3 -c 'import json, sys; print(" ".join(str(r.get("dport", "")) for r in json.load(sys.stdin)))' || true)
  for rule in "3000:Outline (Caddy via Tailscale)" "8090:wiki-sync" "8384:Syncthing GUI" "22000:Syncthing from the hub"; do
    port=${rule%%:*} comment=${rule#*:}
    [[ " $have " == *" $port "* ]] ||
      pvesh create "$fw/rules" --type in --action ACCEPT --proto tcp --dport "$port" --source 192.168.0.0/24 --comment "$comment" --enable 1
  done
  pvesh set "$fw/options" --enable 1 --policy_in DROP --policy_out ACCEPT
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
