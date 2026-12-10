#!/usr/bin/env bash
# Binds a folder on the OMV share into a container. This is how every system
# here gets shared storage: its create-lxc.sh and update-lxc.sh run it
# (through a short wrapper such as platform-mount.sh), so the bind is made on
# install and checked again on every update.
#
# Proxmox mounts the share (a storage, NFS or CIFS) on every node at
# /mnt/pve/<ID>. This makes <ID>/<folder> and its subfolders, makes sure the
# CT's root can write there (uid 100000 on the host: the CTs are
# unprivileged), binds the folder into the CT and restarts the CT when the
# bind is new.
#   - Which storage: --storage, else OMV_STORAGE in /etc/homelab/secrets.env,
#     else it lists the NFS and CIFS storages and asks once. The choice (or a
#     new --storage) is saved there for every later run and every other system.
#   - NFS: the folder is handed to uid 100000 (chown).
#   - CIFS can't change owners: the storage's mount options set one owner for
#     every file. If uid 100000 can't write, it adds
#     uid=100000,gid=100000,file_mode=0770,dir_mode=0770 to the storage's
#     options (that changes the owner for everything that uses the storage;
#     the host's root can still write) and has Proxmox mount it again on
#     every node.
#   - No NFS or CIFS storage at all: says so and changes nothing (exit 0), so
#     an install carries on and a later run binds the share.
# Bind mounts can only be set by root@pam itself, not with an API token, so
# OpenTofu leaves this to the host.
#
# RUN THIS ON THE PROXMOX HOST, as root, in the checkout:
#   scripts/bind-share.sh --ctid 117 --folder platform --at /mnt/omv \
#       --dirs "backups glitchtip/uploads"          # plan only
#   scripts/bind-share.sh ... --yes                 # apply
# Options: --storage ID, --mp mp0 (the CT's mount point slot)
set -euo pipefail

CT_ROOT_ID=100000
CIFS_OPTS="uid=$CT_ROOT_ID,gid=$CT_ROOT_ID,file_mode=0770,dir_mode=0770"

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  local confirm=no storage="" ctid="" folder="" at="" dirs="" slot=mp0 args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --storage) storage=$2; shift 2 ;;
      --ctid) ctid=$2; shift 2 ;;
      --folder) folder=$2; shift 2 ;;
      --at) at=$2; shift 2 ;;
      --dirs) dirs=$2; shift 2 ;;
      --mp) slot=$2; shift 2 ;;
      -h|--help) sed -n '2,32p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  [[ -n "$ctid" && -n "$folder" && -n "$at" ]] || die "--ctid, --folder and --at are needed (--help)"
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"
  load_secrets

  local node
  node=$(ct_node "$ctid")
  [[ -n "$node" ]] || die "CT $ctid not found in the cluster - create it first"

  # ---- which storage ----
  local choices
  choices=$(share_storages)
  [[ -n "$storage" ]] || storage=${OMV_STORAGE:-}
  echo
  if [[ -z "$storage" ]]; then
    if [[ -z "$choices" ]]; then
      echo "  OMV share   no NFS or CIFS storage in Proxmox yet. Add the share"
      echo "              (Datacenter -> Storage -> Add), then run this again. Nothing changed."
      return 0
    fi
    if [[ $confirm != yes ]]; then
      echo "  OMV share   not chosen yet; --yes asks which one: $(tr '\n' ' ' <<<"$choices")"
      echo
      echo "plan only - nothing changed. Run again with --yes."
      return 0
    fi
    pick_storage "$choices"
  fi
  if [[ $confirm == yes && "$storage" != "${OMV_STORAGE:-}" ]]; then
    storage_active "$storage" || die "storage $storage is not active (pvesm status)"
    set_secret OMV_STORAGE "$storage"
    echo "  saved as OMV_STORAGE in $HOMELAB_SECRETS"
  fi
  storage_active "$storage" ||
    die "storage $storage is not active (pvesm status). Check the share, or change OMV_STORAGE in $HOMELAB_SECRETS"
  local type
  type=$(pvesm status 2>/dev/null | awk -v s="$storage" '$1 == s {print $2}')
  [[ $type == nfs || $type == cifs ]] || die "storage $storage is $type; the OMV share must be NFS or CIFS"

  # ---- what is there ----
  local mnt_root=${HOMELAB_PVE_MNT:-/mnt/pve}
  local share="$mnt_root/$storage" box="$mnt_root/$storage/$folder"
  local want="$box,mp=$at" current state fix_cifs=no bind=no restart=no
  current=$(ct_config "$node" "$ctid" "$slot")
  state=$(ct_config "$node" "$ctid" status)
  if [[ $type == cifs ]] && ! ct_root_can_write "$share"; then fix_cifs=yes; fi
  if [[ "$current" != "$want" ]]; then
    [[ -z "$current" ]] ||
      die "CT $ctid already uses $slot for something else ($current) - pick a free slot with --mp, or remove it by hand if it is not needed"
    bind=yes
  fi
  [[ $state == running && ( $bind == yes || $fix_cifs == yes ) ]] && restart=yes

  local d list=""
  for d in $dirs; do list+=" $box/$d"; done
  echo "  storage   $storage ($type), mounted at $share"
  echo "  folders   ${list:-$box}"
  if [[ $type == nfs ]]; then
    echo "  owner     uid $CT_ROOT_ID (the CT's root), by chown"
  elif [[ $fix_cifs == yes ]]; then
    echo "  writable  NO for the CT's root. Will add $CIFS_OPTS to the storage's"
    echo "            options (every user of $storage gets that owner) and mount it again on every node"
  else
    echo "  writable  yes, by the CT's root (uid $CT_ROOT_ID)"
  fi
  if [[ $bind == yes ]]; then echo "  bind      will run: pct set $ctid -$slot $want"
  else echo "  bind      $slot = $want (already)"; fi
  [[ $restart == yes ]] && echo "  restart   CT $ctid on $node, so it sees the share"

  if [[ $confirm != yes ]]; then
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  if [[ $fix_cifs == yes ]]; then
    say "CIFS: the CT's root as the share's owner"
    set_cifs_options "$storage"
    remount_everywhere "$storage" "$share"
    ct_root_can_write "$share" ||
      die "the CT's root still can't write to $share. The OMV user in the storage's credentials needs write access to the share (OMV -> Shared folders -> Permissions)"
  fi

  say "folders on the share"
  # shellcheck disable=SC2086 # $list is the space-separated folder list
  mkdir -p "$box" $list
  if [[ $type == nfs ]]; then
    chown -R "$CT_ROOT_ID:$CT_ROOT_ID" "$box" ||
      die "could not hand $box to uid $CT_ROOT_ID - export the share with all_squash,anonuid=$CT_ROOT_ID,anongid=$CT_ROOT_ID in OMV (docs/PLATFORM.md)"
  fi
  ct_root_can_write "$box" || die "the CT's root can't write to $box"

  if [[ $bind == yes ]]; then
    say "binding into CT $ctid"
    pvesh set "/nodes/$node/lxc/$ctid/config" "-$slot" "$want"
  fi
  if [[ $restart == yes ]]; then
    say "restarting CT $ctid"
    pvesh create "/nodes/$node/lxc/$ctid/status/reboot" >/dev/null
    wait_for "CT $ctid to start again" 120 run_on "$node" pct exec "$ctid" -- true
  fi
  if [[ $state == running || $restart == yes ]]; then
    run_on "$node" pct exec "$ctid" -- sh -c "touch '$at/.bind-probe' && rm '$at/.bind-probe'" ||
      die "CT $ctid can't write to $at - look at the owner of $box"
  fi
  say "done - CT $ctid has $storage/$folder at $at"
}

# share_storages: the active NFS and CIFS storages, one ID per line.
share_storages() {
  pvesm status 2>/dev/null | awk 'NR > 1 && ($2 == "nfs" || $2 == "cifs") && $3 == "active" {print $1}'
}

storage_active() {
  pvesm status 2>/dev/null | awk -v s="$1" '$1 == s && $3 == "active" {f = 1} END {exit !f}'
}

# pick_storage LIST: ask which storage is the OMV share; sets $storage.
pick_storage() {
  local list i ans
  mapfile -t list <<<"$1"
  [[ -t 0 ]] || die "which storage is the OMV share? Run this in a terminal to choose, or pass --storage ID"
  echo "  Which Proxmox storage is the OMV share?"
  for i in "${!list[@]}"; do echo "    $((i + 1))) ${list[$i]}"; done
  read -rp "  Number [1]: " ans
  ans=${ans:-1}
  if ! [[ "$ans" =~ ^[0-9]+$ ]] || (( ans < 1 || ans > ${#list[@]} )); then die "no such choice: $ans"; fi
  storage=${list[$((ans - 1))]}
}

# ct_config NODE CTID KEY: one value from the CT's config, or its run state
# for KEY=status; empty when there is none.
ct_config() {
  local path="/nodes/$1/lxc/$2/config" key=$3
  [[ $key == status ]] && path="/nodes/$1/lxc/$2/status/current"
  pvesh get "$path" --output-format json 2>/dev/null | python3 -c '
import json, sys
try:
    print(json.load(sys.stdin).get(sys.argv[1], ""))
except ValueError:
    print("")' "$key"
}

# set_cifs_options ID: the CT-root owner options added to the storage's own,
# replacing any uid/gid/file_mode/dir_mode it had.
set_cifs_options() {
  local opts
  opts=$(pvesh get "/storage/$1" --output-format json 2>/dev/null | python3 -c '
import json, sys
try:
    old = json.load(sys.stdin).get("options", "")
except ValueError:
    old = ""
keep = [o for o in old.split(",") if o and o.split("=")[0] not in ("uid", "gid", "file_mode", "dir_mode")]
print(",".join(keep + [sys.argv[1]]))' "$CIFS_OPTS")
  echo "  pvesm set $1 --options $opts"
  pvesm set "$1" --options "$opts"
}

# remount_everywhere ID PATH: unmount the share on every node and let Proxmox
# mount it again with the new options (pvesm status mounts what is missing).
remount_everywhere() {
  local n
  for n in $(pvesh get /nodes --output-format json | python3 -c '
import json, sys
print(" ".join(x["node"] for x in json.load(sys.stdin) if x.get("status") == "online"))'); do
    echo "  mounting it again on $n"
    run_on "$n" sh -c "if mountpoint -q '$2'; then umount -l '$2'; fi; pvesm status >/dev/null 2>&1 || true"
  done
  wait_for "Proxmox to mount $1 again" 120 mountpoint -q "$2"
}

# ct_root_can_write DIR: whether the CT's root (uid 100000 here) may write DIR.
ct_root_can_write() {
  setpriv --reuid="$CT_ROOT_ID" --regid="$CT_ROOT_ID" --clear-groups test -w "$1"
}

main "$@"
