#!/usr/bin/env bash
# Creates and fully sets up the platform box: CT 117 on eiyan2, the GitHub
# runner and GlitchTip on one Docker engine, with the control panel on :8080
# (docs/PLATFORM.md). One command for the whole install: it makes the CT with
# pct, Ansible installs it, and it asks for what only you can give. Each step
# is skipped when it is already done, so after a failure run it again and it
# carries on from where it stopped.
#
# RUN THIS ON THE PROXMOX HOST, as root. Downloaded on its own it makes
# /home/scripts/homelab a checkout of the repo and carries on from there:
#
#   mkdir -p /home/scripts/homelab && cd /home/scripts/homelab
#   curl -fsSLO https://raw.githubusercontent.com/eiyanproject/homelab/main/scripts/create-lxc.sh
#   bash create-lxc.sh          # what is done and what it would do; changes nothing
#   bash create-lxc.sh --yes    # do the missing steps
#
# The wiki box (CT 118) is the same command with "wiki" first:
#   create-lxc.sh wiki [--yes]   (scripts/create-wiki.sh, docs/WIKI.md)
# and the wardrobe box (CT 119) with "wardrobe":
#   create-lxc.sh wardrobe [--yes]   (scripts/create-wardrobe.sh, docs/WARDROBE.md)
#
# After that: /home/scripts/homelab/scripts/create-lxc.sh (it pulls itself).
# It asks for the GitHub token and the panel password itself, in the
# terminal, without echo.
#
# The CT is privileged with nesting and mount=cifs, like the video editor's:
# the panel mounts the OMV share itself (Settings -> Storage). Only root@pam
# may set feature flags on a privileged CT, so this makes it with pct, not
# OpenTofu (tofu/host-guests.tf lists it for the inventory).
#
# Options:
#   --yes         apply; without it you get the plan and nothing changes
#   --recreate    CT 117 exists but unprivileged (made by OpenTofu before
#                 2026-12-10): destroy it and make it again, privileged. Its
#                 GlitchTip data, panel login and keys go with it
#
# Steps:
#   0 push access       a deploy key, so the OpenTofu state can be pushed
#   1 host tools        scripts/setup-host.sh (OpenTofu, Ansible, Proxmox token)
#   2 GitHub token      GH_RUNNER_PAT in /etc/homelab/secrets.env
#   3 the CT            pct create, privileged, nesting + mount=cifs, firewall
#   4 install           scripts/ansible.sh platform (a snapshot first)
#   5 panel login       platform-panel adduser (prints the TOTP key once)
#   6 host-timer key    platform-panel addkey, saved as PLATFORM_READ_KEY
#   7 runner tokens     scripts/runner-token.sh --install-timer
#
# HOMELAB_DIR picks another folder for the checkout. Updating later:
# scripts/update-lxc.sh.
set -euo pipefail

CTID=117
GUEST=platform
NEW_NODE=eiyan2      # tofu/host-guests.tf
IP=192.168.0.117
ROOTFS=local-lvm
NEED_GB=16           # 12 ran out under catalog-api's Rust coverage build (2026-12-13)
HOMELAB_REPO=${HOMELAB_REPO:-https://github.com/eiyanproject/homelab.git}
HOMELAB_DIR=${HOMELAB_DIR:-/home/scripts/homelab}
PANEL=${PLATFORM_PANEL_URL:-http://192.168.0.117:8080}
PVE_DIR=${HOMELAB_PVE_DIR:-/etc/pve}   # tests point this elsewhere
# What CT 117's root may not do. LXC's Alpine and Proxmox's privileged configs
# also drop mknod and audit_write, which Docker gives every container, so no
# container starts ("unable to apply caps"). This keeps the rest dropped.
CAP_DROP="ipc_owner mac_admin mac_override sys_module sys_nice sys_pacct sys_rawio sys_resource sys_time sys_tty_config syslog wake_alarm"
DB=/var/lib/platform/panel.db
OPT=${HOMELAB_OPT:-/opt/homelab}

main() {
  [[ -f "$(dirname "$0")/lib.sh" ]] || standalone "$@"
  local here root steps
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures
  steps=${HOMELAB_STEPS:-$here}   # tests point this at stand-ins

  # Which box: platform (CT 117, the default), wiki (CT 118, create-wiki.sh) or
  # wardrobe (CT 119, create-wardrobe.sh).
  case "${1:-}" in
    wiki) shift; exec bash "$here/create-wiki.sh" "$@" ;;
    wardrobe) shift; exec bash "$here/create-wardrobe.sh" "$@" ;;
    platform) shift ;;
  esac

  local confirm=no recreate=no args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --recreate) recreate=yes; shift ;;
      -h|--help) sed -n '2,51p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1   # pulled once above; the steps don't pull again
  load_secrets

  # ---- what is there (read-only) ----
  local push=no tools=no pat=no node priv="" installed=no owner=no readkey=no timer=no
  if command -v tofu >/dev/null && [[ -x "$OPT/venv/bin/ansible-playbook" ]] &&
     has_secret PVE_API_TOKEN && has_secret TOFU_STATE_PASSPHRASE &&
     grep -qs '^alpine_template' "$root/tofu/site.auto.tfvars"; then tools=yes; fi
  can_push "$root" && push=yes
  has_secret GH_RUNNER_PAT && pat=yes
  node=$(ct_node "$CTID")
  if [[ -n "$node" ]]; then
    priv=$(ct_conf "$node" unprivileged)   # "1" = unprivileged, "" or "0" = privileged
    if [[ "$priv" != 1 ]] && run_on "$node" pct exec "$CTID" -- test -x /usr/local/bin/platform-panel 2>/dev/null; then
      installed=yes
      [[ "$(owners "$node")" -ge 1 ]] && owner=yes
      has_secret PLATFORM_READ_KEY && [[ "$(keys "$node")" -ge 1 ]] && readkey=yes
    fi
  fi
  systemctl is-enabled homelab-runner-token.timer >/dev/null 2>&1 && timer=yes

  local old=no
  [[ -n "$node" && "$priv" == 1 ]] && old=yes
  if [[ $old == yes && $recreate != yes ]]; then
    echo
    echo "  CT $CTID is unprivileged (OpenTofu made it), so its panel cannot mount the"
    echo "  OMV share. Run again with --recreate --yes: that destroys CT $CTID and makes"
    echo "  it again, privileged. GlitchTip's data, the panel login and its keys go"
    echo "  with it (you set the login up again; the runners re-register by themselves)."
    [[ $confirm != yes ]] || exit 1
  fi

  local free_gb=""
  [[ -n "$node" ]] || free_gb=$(storage_free_gb "$NEW_NODE" "$ROOTFS")

  echo
  echo "  platform box: CT $CTID ($GUEST) on ${node:-$NEW_NODE}, panel $PANEL"
  echo
  row "0 push access (OpenTofu state)" "$push" "makes a deploy key; you add it in GitHub"
  row "1 host tools" "$tools" "setup-host.sh"
  row "2 GitHub token GH_RUNNER_PAT" "$pat" "asks for it"
  if [[ $old == yes ]]; then row "3 CT $CTID privileged" no "DESTROYS the unprivileged CT $CTID, then pct create (--recreate)"
  elif [[ -n "$node" ]]; then row "3 CT $CTID privileged" yes "(nesting + mount=cifs checked on every run)"
  else row "3 CT $CTID privileged" no "pct create (${free_gb:-?} GB free on $ROOTFS on $NEW_NODE, needs $NEED_GB)"; fi
  row "4 installed" "$installed" "ansible.sh platform --yes (runs every time: snapshot, then only what changed)"
  row "5 panel login" "$owner" "asks for a password, prints the TOTP key"
  row "6 host-timer key PLATFORM_READ_KEY" "$readkey" "platform-panel addkey, saved without showing it"
  row "7 runner token timer" "$timer" "runner-token.sh --install-timer"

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
    say "0/7 push access"
    setup_deploy_key "$root"
  fi

  if [[ $tools == no ]]; then
    say "1/7 host tools"
    "$steps/setup-host.sh" --yes
    load_secrets
  fi

  if [[ $pat == no ]]; then
    say "2/7 GitHub token"
    echo "  A fine-grained token: owner eiyanproject, only the runner's repos,"
    echo "  Administration: Read and write, nothing else (docs/PLATFORM.md)."
    ask_secret GH_RUNNER_PAT "GitHub token"
    load_secrets
  fi

  if [[ $old == yes ]]; then
    say "3/7 destroying the unprivileged CT $CTID (--recreate)"
    run_on "$node" pct stop "$CTID" 2>/dev/null || true
    run_on "$node" pct destroy "$CTID" --purge 1
    "$steps/tofu.sh" --forget "module.guest[\"$GUEST\"]" --yes
    node=""
  fi

  if [[ -z "$node" ]]; then
    say "3/7 the CT"
    [[ -z "$free_gb" || "$free_gb" -ge "$NEED_GB" ]] ||
      die "$ROOTFS on $NEW_NODE has $free_gb GB free; CT $CTID needs $NEED_GB"
    make_ct "$root"
    node=$NEW_NODE
  else
    ensure_features "$node"
  fi
  # Again on every run, so a run that stopped half-way is finished.
  ensure_firewall "$node"
  local running=no
  grep -q running <<<"$(run_on "$node" pct status "$CTID")" && running=yes
  local caps=0
  ensure_caps "$node" || caps=$?
  case $caps in
    0) [[ $running == no ]] || { echo "  capabilities changed - restarting CT $CTID"; run_on "$node" pct reboot "$CTID"; } ;;
    3) ;;
    *) die "could not set the capabilities in $PVE_DIR/nodes/$node/lxc/$CTID.conf" ;;
  esac
  [[ $running == yes ]] || run_on "$node" pct start "$CTID"
  wait_network "$node"

  say "4/7 install"
  "$steps/ansible.sh" "$GUEST" --yes
  wait_for "the panel ($PANEL/readyz)" 180 curl -fsS -m 3 -o /dev/null "$PANEL/readyz"

  if [[ "$(owners "$node")" -lt 1 ]]; then
    say "5/7 panel login"
    local pw pw2
    [[ -t 0 ]] || die "the panel login needs a password - run this script in a terminal"
    read -rsp "  Panel password (12 characters or more): " pw; echo
    read -rsp "  Again: " pw2; echo
    [[ "$pw" == "$pw2" ]] || die "the two passwords differ - run it again"
    [[ ${#pw} -ge 12 ]] || die "the password needs 12 characters or more"
    printf '%s\n' "$pw" | run_on "$node" pct exec "$CTID" -- /usr/local/bin/platform-panel adduser
    unset pw pw2
    echo "  Add that key to your authenticator app now: it is not shown again."
  fi

  if ! has_secret PLATFORM_READ_KEY || [[ "$(keys "$node")" -lt 1 ]]; then
    say "6/7 host-timer key"
    # A key an interrupted run made was never saved, so replace it.
    run_on "$node" pct exec "$CTID" -- sqlite3 "$DB" "DELETE FROM api_keys WHERE name = 'host-timer';"
    local tok
    tok=$(run_on "$node" pct exec "$CTID" -- /usr/local/bin/platform-panel addkey --name host-timer --actions runner_repos | tail -n 1)
    [[ "$tok" =~ ^pk_[A-Za-z0-9_-]{40,}$ ]] || die "platform-panel addkey printed no key"
    set_secret PLATFORM_READ_KEY "$tok"
    unset tok
    load_secrets
    echo "  saved as PLATFORM_READ_KEY in $HOMELAB_SECRETS (not shown)"
  fi

  if [[ $timer == no ]]; then
    say "7/7 runner tokens"
    "$steps/runner-token.sh" --install-timer --yes
  fi

  say "done - the platform box is up at $PANEL"
  cat <<NEXT

  Still by hand (docs/PLATFORM.md):
    - Panel -> Settings -> Unlock changes -> Storage: the OMV share
      (\\\\192.168.0.100\\<share>, its user and password), Test, Save, then Mount.
      Backups and GlitchTip's uploads go there.
    - Same page: paste the age public key (age1...). Backups are refused until
      it is set. Then Status -> Back up now.
    - GlitchTip's first account:
        pct exec $CTID -- docker compose -f /opt/glitchtip/compose.yaml exec web ./manage.py createsuperuser
      (on $node), then the organization, projects and each app's SENTRY_DSN.
    - Register platform (:8080) and glitchtip (:8000) on both mon LXCs.
    - GitHub repo variable RUNS_ON = ["self-hosted","homelab"], then run Samples.
NEXT
}

# make_ct ROOT: create CT 117 the way modules/lxc makes a guest, but
# privileged with nesting and mount=cifs (root@pam only), then start it.
make_ct() {
  local tfvars="$1/tofu/site.auto.tfvars" template gateway prefix
  template=$(tfvar "$tfvars" alpine_template)
  gateway=$(tfvar "$tfvars" gateway)
  prefix=$(tfvar "$tfvars" lan_prefix)
  [[ -n "$template" && -n "$gateway" ]] || die "$tfvars has no alpine_template or gateway - run scripts/setup-host.sh --yes"
  run_on "$NEW_NODE" pct create "$CTID" "$template" --hostname "$GUEST" --ostype alpine \
    --unprivileged 0 --features nesting=1,mount=cifs \
    --cores 4 --memory 3072 --swap 512 --rootfs "$ROOTFS:$NEED_GB" \
    --net0 "name=eth0,bridge=vmbr0,firewall=1,ip=$IP/${prefix:-24},gw=$gateway" \
    --onboot 1 --tags "ci;monitoring;host-script" \
    --description "The platform box. Made by scripts/create-lxc.sh (eiyanproject/homelab), not OpenTofu."
}

# ensure_firewall NODE: inbound only GlitchTip and the panel, from the LAN;
# rules that are already there are not added twice.
ensure_firewall() {
  local fw="/nodes/$1/lxc/$CTID/firewall" have port comment
  have=$(pvesh get "$fw/rules" --output-format json 2>/dev/null |
    python3 -c 'import json, sys; print(" ".join(str(r.get("dport", "")) for r in json.load(sys.stdin)))' || true)
  for rule in "8080:platform panel" "8000:GlitchTip"; do
    port=${rule%%:*} comment=${rule#*:}
    [[ " $have " == *" $port "* ]] ||
      pvesh create "$fw/rules" --type in --action ACCEPT --proto tcp --dport "$port" --source 192.168.0.0/24 --comment "$comment" --enable 1
  done
  pvesh set "$fw/options" --enable 1 --policy_in DROP --policy_out ACCEPT
}

# wait_network NODE: the CT can reach the Alpine mirror (what the install
# needs). If not, show its address, route and DNS, so the cause is in view.
wait_network() {
  local i
  for ((i = 0; i < 90; i += 5)); do
    run_on "$1" pct exec "$CTID" -- wget -q -T 5 -O /dev/null http://dl-cdn.alpinelinux.org/alpine/ >/dev/null 2>&1 && return 0
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  echo "  CT $CTID can't reach dl-cdn.alpinelinux.org. What it has:"
  run_on "$1" pct exec "$CTID" -- sh -c 'ip -4 addr show eth0; ip -4 route; cat /etc/resolv.conf; ping -c1 -W2 192.168.0.1' 2>&1 | sed 's/^/    /' || true
  die "CT $CTID has no network - run this script again once it has"
}

# ensure_caps NODE: CT 117's config drops exactly CAP_DROP (an empty
# lxc.cap.drop first clears what the included configs drop). Returns 0 when
# it changed the config, 3 when it was already so.
ensure_caps() {
  python3 - "$PVE_DIR/nodes/$1/lxc/$CTID.conf" "$CAP_DROP" <<'PY'
import sys
path, drop = sys.argv[1], sys.argv[2]
lines = open(path).read().splitlines()
cut = next((i for i, l in enumerate(lines) if l.startswith("[")), len(lines))
main, rest = lines[:cut], lines[cut:]
want = ["lxc.cap.drop:", "lxc.cap.drop: " + drop]
if [l for l in main if l.startswith("lxc.cap.drop")] == want:
    sys.exit(3)
main = [l for l in main if not l.startswith("lxc.cap.drop")]
while main and main[-1] == "":
    main.pop()
out = main + want + ([""] if rest else []) + rest
open(path, "w").write("\n".join(out) + "\n")
PY
}

# ensure_features NODE: nesting and mount=cifs, set again if someone dropped them.
ensure_features() {
  local f
  f=$(ct_conf "$1" features)
  if [[ ",$f," != *",nesting=1,"* || "$f" != *"mount=cifs"* ]]; then
    warn "CT $CTID features were '$f' - setting nesting=1,mount=cifs and restarting it"
    run_on "$1" pct set "$CTID" --features nesting=1,mount=cifs
    run_on "$1" pct reboot "$CTID"
  fi
}

# tfvar FILE NAME: a value from site.auto.tfvars, without quotes.
tfvar() {
  sed -nE "s/^$2 *= *\"?([^\"]*)\"?.*/\1/p" "$1" 2>/dev/null | head -n 1 | tr -d ' '
}

# ct_conf NODE KEY: one key of CT 117's config ("" if not set).
ct_conf() {
  pvesh get "/nodes/$1/lxc/$CTID/config" --output-format json |
    python3 -c 'import json, sys; print(json.load(sys.stdin).get(sys.argv[1], ""))' "$2"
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

# row LABEL yes|no WHAT: one line of the plan.
row() {
  if [[ $2 == yes ]]; then printf '  %-38s done\n' "$1"
  else printf '  %-38s TO DO  %s\n' "$1" "$3"; fi
}

storage_free_gb() {
  pvesh get "/nodes/$1/storage/$2/status" --output-format json 2>/dev/null |
    python3 -c 'import json, sys; print(int(json.load(sys.stdin).get("avail", 0)) // 1024**3)' || true
}

# keys NODE: how many host-timer keys the panel has (0 or 1).
keys() {
  local n
  n=$(run_on "$1" pct exec "$CTID" -- sqlite3 "$DB" "SELECT count(*) FROM api_keys WHERE name = 'host-timer';" 2>/dev/null || true)
  [[ "$n" =~ ^[0-9]+$ ]] && echo "$n" || echo 0
}

# owners NODE: how many panel logins exist (0 or 1).
owners() {
  local n
  n=$(run_on "$1" pct exec "$CTID" -- sqlite3 "$DB" "SELECT count(*) FROM owner;" 2>/dev/null || true)
  [[ "$n" =~ ^[0-9]+$ ]] && echo "$n" || echo 0
}

main "$@"
