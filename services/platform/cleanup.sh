#!/usr/bin/env bash
# Nightly CI clean-up (crond, time set in the panel). Never touches GlitchTip:
#  - stopped containers, except those labelled homelab.part=glitchtip;
#  - images created over CLEANUP_UNUSED_HOURS ago that no container uses,
#    except those labelled homelab.keep=1 (the runner image). GlitchTip's images
#    are always used by its containers, so they stay;
#  - build cache above KEEP_CACHE_BYTES.
#   /opt/platform/cleanup.sh
set -euo pipefail

ENV_FILE=${PLATFORM_CLEANUP_ENV:-/etc/platform/cleanup.env}
STATE=${PLATFORM_STATE:-/var/lib/platform}
CLEANUP_UNUSED_HOURS=72 KEEP_CACHE_BYTES=2147483648
# shellcheck disable=SC1090
[[ -f "$ENV_FILE" ]] && . "$ENV_FILE"

mkdir -p "$STATE"
result() { printf '%s %s %s\n' "$1" "$(date +%s)" "$2" > "$STATE/cleanup-last-result"; }
trap 'result failed "a docker prune failed - see the log"' ERR

before=$(df -Pk / | awk 'NR==2 {print $4}')
docker container prune -f --filter 'label!=homelab.part=glitchtip' >/dev/null
docker image prune -a -f --filter "until=${CLEANUP_UNUSED_HOURS}h" --filter 'label!=homelab.keep=1' >/dev/null
# -a --max-used-space: without -a only unreferenced cache goes; the old
# --keep-storage now means "keep at least".
docker builder prune -a -f --max-used-space "$KEEP_CACHE_BYTES" >/dev/null
after=$(df -Pk / | awk 'NR==2 {print $4}')
msg="freed $(( (after - before) / 1024 )) MiB, $(( after / 1024 )) MiB free"
result ok "$msg"
echo "cleanup ok: $msg"
