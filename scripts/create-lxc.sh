#!/usr/bin/env bash
# Creates and fully sets up the platform box: CT 117 on eiyan2, the GitHub
# runner and GlitchTip on one Docker engine, with the control panel on :8080
# (docs/PLATFORM.md). One command for the whole install: it runs the host
# scripts in order (OpenTofu creates the CT, Ansible installs it) and asks for
# what only you can give. Each step is skipped when it is already done, so
# after a failure run it again and it carries on from where it stopped.
#
# RUN THIS ON THE PROXMOX HOST, as root. Downloaded on its own it makes
# /home/scripts/homelab a checkout of the repo and carries on from there:
#
#   mkdir -p /home/scripts/homelab && cd /home/scripts/homelab
#   curl -fsSLO https://raw.githubusercontent.com/eiyanproject/homelab/main/scripts/create-lxc.sh
#   bash create-lxc.sh          # what is done and what it would do; changes nothing
#   bash create-lxc.sh --yes    # do the missing steps
#
# After that: /home/scripts/homelab/scripts/create-lxc.sh (it pulls itself).
# It asks for the GitHub token and the panel password itself, in the
# terminal, without echo.
#
# Options:
#   --omv-storage ID   also bind this Proxmox storage (the OMV share, NFS or
#                      CIFS) into the CT at /mnt/omv. Without it the box runs
#                      and backups wait; bind it later with
#                      scripts/platform-mount.sh --storage ID --yes
#   --yes              apply; without it you get the plan and nothing changes
#
# Steps:
#   0 push access       a deploy key, so OpenTofu can push its encrypted state
#   1 host tools        scripts/setup-host.sh (OpenTofu, Ansible, Proxmox token)
#   2 GitHub token      GH_RUNNER_PAT in /etc/homelab/secrets.env
#   3 the CT            scripts/tofu.sh, this guest only
#   4 OMV share         scripts/platform-mount.sh (only with --omv-storage)
#   5 install           scripts/ansible.sh platform (a snapshot first)
#   6 panel login       platform-panel adduser (prints the TOTP key once)
#   7 host-timer key    platform-panel addkey, saved as PLATFORM_READ_KEY
#   8 runner tokens     scripts/runner-token.sh --install-timer
#
# HOMELAB_DIR picks another folder for the checkout. Updating later:
# scripts/update-lxc.sh.
set -euo pipefail

CTID=117
GUEST=platform
NEW_NODE=eiyan2      # tofu/guests.tf
ROOTFS=local-lvm     # tofu/modules/lxc, var.storage
NEED_GB=12           # tofu/guests.tf, disk_gb
HOMELAB_REPO=${HOMELAB_REPO:-https://github.com/eiyanproject/homelab.git}
HOMELAB_DIR=${HOMELAB_DIR:-/home/scripts/homelab}
PANEL=${PLATFORM_PANEL_URL:-http://192.168.0.117:8080}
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

  local confirm=no omv_storage="" args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --omv-storage) omv_storage=$2; shift 2 ;;
      -h|--help) sed -n '2,42p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  export HOMELAB_NO_PULL=1   # pulled once above; the steps don't pull again
  load_secrets

  # ---- what is there (read-only) ----
  local push=no tools=no omv=no pat=no node mounted=no installed=no owner=no readkey=no timer=no
  if command -v tofu >/dev/null && [[ -x "$OPT/venv/bin/ansible-playbook" ]] &&
     has_secret PVE_API_TOKEN && has_secret TOFU_STATE_PASSPHRASE &&
     grep -qs '^alpine_template' "$root/tofu/site.auto.tfvars"; then tools=yes; fi
  can_push "$root" && push=yes
  [[ -n "$omv_storage" ]] && storage_active "$omv_storage" && omv=yes
  has_secret GH_RUNNER_PAT && pat=yes
  node=$(ct_node "$CTID")
  if [[ -n "$node" ]]; then
    [[ "$(mp0 "$node")" == *",mp=/mnt/omv" ]] && mounted=yes
    if run_on "$node" pct exec "$CTID" -- test -x /usr/local/bin/platform-panel 2>/dev/null; then
      installed=yes
      [[ "$(owners "$node")" -ge 1 ]] && owner=yes
    fi
  fi
  has_secret PLATFORM_READ_KEY && readkey=yes
  systemctl is-enabled homelab-runner-token.timer >/dev/null 2>&1 && timer=yes

  local free_gb=""
  [[ -n "$node" ]] || free_gb=$(storage_free_gb "$NEW_NODE" "$ROOTFS")

  echo
  echo "  platform box: CT $CTID ($GUEST) on ${node:-$NEW_NODE}, panel $PANEL"
  echo
  row "0 push access (OpenTofu state)" "$push" "makes a deploy key; you add it in GitHub"
  row "1 host tools" "$tools" "setup-host.sh"
  row "2 GitHub token GH_RUNNER_PAT" "$pat" "asks for it"
  if [[ -n "$node" ]]; then row "3 CT $CTID" yes ""
  else row "3 CT $CTID" no "tofu.sh, this guest only (${free_gb:-?} GB free on $ROOTFS on $NEW_NODE, needs $NEED_GB)"; fi
  if [[ $mounted == yes ]]; then row "4 OMV share bound at /mnt/omv" yes ""
  elif [[ -n "$omv_storage" ]]; then row "4 OMV share bound at /mnt/omv" no "platform-mount.sh --storage $omv_storage (reboots the CT)"
  else printf '  %-38s later  platform-mount.sh --storage <ID> --yes; backups wait until then\n' "4 OMV share bound at /mnt/omv"; fi
  row "5 installed" "$installed" "ansible.sh platform --yes (runs every time: snapshot, then only what changed)"
  row "6 panel login" "$owner" "asks for a password, prints the TOTP key"
  row "7 host-timer key PLATFORM_READ_KEY" "$readkey" "platform-panel addkey, saved without showing it"
  row "8 runner token timer" "$timer" "runner-token.sh --install-timer"

  if [[ $confirm != yes ]]; then
    if [[ $tools == no ]]; then
      say "the host tools step would do this:"
      "$steps/setup-host.sh"
    elif [[ -z "$node" ]]; then
      say "OpenTofu would do this (only CT $CTID):"
      "$steps/tofu.sh" --target "module.guest[\"$GUEST\"]"
    fi
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  [[ -z "$omv_storage" || $omv == yes ]] ||
    die "storage $omv_storage is not active in Proxmox (pvesm status) - check the name, or leave --omv-storage out and bind it later"

  if [[ $push == no ]]; then
    say "0/8 push access"
    setup_deploy_key "$root"
  fi

  if [[ $tools == no ]]; then
    say "1/8 host tools"
    "$steps/setup-host.sh" --yes
    load_secrets
  fi

  if [[ $pat == no ]]; then
    say "2/8 GitHub token"
    echo "  A fine-grained token: owner eiyanproject, only the runner's repos,"
    echo "  Administration: Read and write, nothing else (docs/PLATFORM.md)."
    ask_secret GH_RUNNER_PAT "GitHub token"
    load_secrets
  fi

  if [[ -z "$node" ]]; then
    say "3/8 the CT"
    [[ -z "$free_gb" || "$free_gb" -ge "$NEED_GB" ]] ||
      die "$ROOTFS on $NEW_NODE has $free_gb GB free; CT $CTID needs $NEED_GB"
    "$steps/tofu.sh" --target "module.guest[\"$GUEST\"]" --yes
    node=$(ct_node "$CTID")
    [[ -n "$node" ]] || die "OpenTofu finished but CT $CTID is not in the cluster"
  fi

  if [[ $mounted == no && -n "$omv_storage" ]]; then
    say "4/8 OMV share"
    "$steps/platform-mount.sh" --storage "$omv_storage" --yes
    wait_for "CT $CTID to start again" 120 run_on "$node" pct exec "$CTID" -- true
  fi

  say "5/8 install"
  "$steps/ansible.sh" "$GUEST" --yes
  wait_for "the panel ($PANEL/readyz)" 180 curl -fsS -m 3 -o /dev/null "$PANEL/readyz"

  if [[ "$(owners "$node")" -lt 1 ]]; then
    say "6/8 panel login"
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

  if ! has_secret PLATFORM_READ_KEY; then
    say "7/8 host-timer key"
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
    say "8/8 runner tokens"
    "$steps/runner-token.sh" --install-timer --yes
  fi

  say "done - the platform box is up at $PANEL"
  cat <<NEXT

  Still by hand (docs/PLATFORM.md):
    - The OMV share, if not bound yet: scripts/platform-mount.sh --storage <ID> --yes
    - Panel -> Settings -> Unlock changes: paste the age public key (age1...).
      Backups are refused until it is set. Then Status -> Back up now.
    - GlitchTip's first account:
        pct exec $CTID -- docker compose -f /opt/glitchtip/compose.yaml exec web ./manage.py createsuperuser
      (on $node), then the organization, projects and each app's SENTRY_DSN.
    - Register platform (:8080) and glitchtip (:8000) on both mon LXCs.
    - GitHub repo variable RUNS_ON = ["self-hosted","homelab"], then run Samples.
NEXT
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

storage_active() {
  pvesm status 2>/dev/null | awk -v s="$1" '$1 == s && $3 == "active" {f = 1} END {exit !f}'
}

storage_free_gb() {
  pvesh get "/nodes/$1/storage/$2/status" --output-format json 2>/dev/null |
    python3 -c 'import json, sys; print(int(json.load(sys.stdin).get("avail", 0)) // 1024**3)' || true
}

mp0() {
  pvesh get "/nodes/$1/lxc/$CTID/config" --output-format json |
    python3 -c 'import json, sys; print(json.load(sys.stdin).get("mp0", ""))'
}

# owners NODE: how many panel logins exist (0 or 1).
owners() {
  local n
  n=$(run_on "$1" pct exec "$CTID" -- sqlite3 "$DB" "SELECT count(*) FROM owner;" 2>/dev/null || true)
  [[ "$n" =~ ^[0-9]+$ ]] && echo "$n" || echo 0
}

# wait_for WHAT SECONDS CMD...: retry CMD every 5 s until it succeeds.
wait_for() {
  local what=$1 secs=$2 i; shift 2
  for ((i = 0; i < secs; i += 5)); do
    "$@" >/dev/null 2>&1 && return 0
    sleep "${HOMELAB_WAIT_STEP:-5}"
  done
  die "gave up waiting for $what after $secs s - run this script again once it is up"
}

main "$@"
