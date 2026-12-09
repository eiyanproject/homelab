#!/usr/bin/env bash
# Binds the OMV share into the platform box (CT 117) at /mnt/omv, for its
# backups and GlitchTip's uploads. Proxmox mounts the share on every node once
# it is added as storage; this makes the box's folder on it and binds it in.
# Bind mounts can only be set by root, so OpenTofu leaves this to the host.
#
# Before: add the share in Proxmox (Datacenter -> Storage -> Add -> NFS or
# CIFS). See docs/PLATFORM.md. NFS: the box's folder is handed to the CT's
# root (uid 100000). CIFS can't change owners - its mount options fix one
# owner for every file - so this checks uid 100000 can write there and, if it
# can't, says which storage option to set (it never changes the storage).
#
# RUN THIS ON THE PROXMOX HOST, in the checkout.
#   scripts/platform-mount.sh          # plan only
#   scripts/platform-mount.sh --yes    # make the folders, bind, reboot CT 117
# Options: --storage ID (default omv-homelab), --ctid N (default 117)
set -euo pipefail

# The unprivileged CT's root is uid/gid 100000 on the host.
CT_ROOT_ID=100000

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  local confirm=no storage=omv-homelab ctid=117
  local args=("$@")
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --storage) storage=$2; shift 2 ;;
      --ctid) ctid=$2; shift 2 ;;
      -h|--help) sed -n '2,14p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  [[ $confirm == yes ]] && self_pull "$root" "$0" "${args[@]}"

  if ! pvesm status 2>/dev/null | awk -v s="$storage" '$1 == s && $3 == "active" {found=1} END {exit !found}'; then
    die "storage $storage is not active. Add the OMV share first: Datacenter → Storage → Add → NFS or CIFS, ID $storage (docs/PLATFORM.md)"
  fi
  local type
  type=$(pvesm status 2>/dev/null | awk -v s="$storage" '$1 == s {print $2}')

  local mnt_root=${HOMELAB_PVE_MNT:-/mnt/pve}
  local share="$mnt_root/$storage" box="$mnt_root/$storage/platform"
  local want="$box,mp=/mnt/omv"

  local node
  node=$(pvesh get /cluster/resources --type vm --output-format json | python3 -c '
import json, sys
ctid = int(sys.argv[1])
print(next((g["node"] for g in json.load(sys.stdin) if g.get("vmid") == ctid), ""))' "$ctid")
  [[ -n "$node" ]] || die "CT $ctid not found in the cluster - create it first (scripts/tofu.sh --yes)"

  local current
  current=$(pvesh get "/nodes/$node/lxc/$ctid/config" --output-format json | python3 -c '
import json, sys
print(json.load(sys.stdin).get("mp0", ""))')

  echo
  echo "  storage   $storage ($type), mounted at $share"
  if [[ $type == cifs ]]; then
    echo "  folders   $box/backups, $box/glitchtip/uploads (CIFS: owner set by the mount options)"
    if ct_root_can_write "$share"; then
      echo "  writable  yes, by the CT's root (uid $CT_ROOT_ID)"
    else
      die "the CT's root (uid $CT_ROOT_ID on this host) can't write to $share. A CIFS mount gives every file one owner,
  set by the storage's mount options. Add them (this changes it for everything that uses $storage;
  root on the host can still write), then let Proxmox mount it again:
    pvesm set $storage --options uid=$CT_ROOT_ID,gid=$CT_ROOT_ID,file_mode=0770,dir_mode=0770
    umount $share        # on every node; Proxmox mounts it again within a minute
  The OMV user in the storage's credentials also needs write access to the share."
    fi
  else
    echo "  folders   $box/backups, $box/glitchtip/uploads (owner $CT_ROOT_ID, the CT's root)"
  fi
  echo "  CT        $ctid on $node, mp0 now: ${current:-none}"
  if [[ "$current" == "$want" ]]; then
    echo "  mp0       already bound - nothing to change"
    return 0
  fi
  [[ -z "$current" ]] || die "CT $ctid already has a different mp0 ($current) - remove it by hand if it is not needed"
  echo "  will run  pct set $ctid -mp0 $want   (then reboot CT $ctid)"

  if [[ $confirm != yes ]]; then
    echo
    echo "plan only - nothing changed. Run again with --yes."
    return 0
  fi

  say "folders on the share"
  mkdir -p "$box/backups" "$box/glitchtip/uploads"
  if [[ $type == cifs ]]; then
    ct_root_can_write "$box/backups" || die "the CT's root can't write to $box/backups - see the CIFS note above"
  else
    chown -R "$CT_ROOT_ID:$CT_ROOT_ID" "$box" ||
      die "could not hand $box to uid $CT_ROOT_ID - export the share with all_squash,anonuid=$CT_ROOT_ID,anongid=$CT_ROOT_ID in OMV (docs/PLATFORM.md)"
  fi

  say "binding into CT $ctid"
  pvesh set "/nodes/$node/lxc/$ctid/config" -mp0 "$want"
  pvesh create "/nodes/$node/lxc/$ctid/status/reboot" >/dev/null
  say "done - CT $ctid sees the share at /mnt/omv"
}

# ct_root_can_write DIR: whether the CT's root (uid 100000 here) may write DIR.
ct_root_can_write() {
  setpriv --reuid="$CT_ROOT_ID" --regid="$CT_ROOT_ID" --clear-groups test -w "$1"
}

main "$@"
