#!/usr/bin/env bash
# Binds the OMV share into the platform box (CT 117) at /mnt/omv: its backups
# and GlitchTip's uploads. create-lxc.sh and update-lxc.sh run it on every
# run; how it works (which storage, CIFS owners, the restart): bind-share.sh.
#
# RUN THIS ON THE PROXMOX HOST, in the checkout.
#   scripts/platform-mount.sh          # plan only
#   scripts/platform-mount.sh --yes    # bind (asks which storage once)
# Options: --storage ID
set -euo pipefail
exec "$(dirname "$0")/bind-share.sh" --ctid 117 --folder platform --at /mnt/omv \
  --dirs "backups glitchtip/uploads" "$@"
