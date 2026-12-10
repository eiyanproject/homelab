#!/usr/bin/env bash
# Nightly backup of the platform box (crond, time set in the panel).
#  1. pg_dump of GlitchTip's database -> /srv/glitchtip/backups/latest.dump
#     (kept here unencrypted, for the restore test and a fast restore);
#  2. that dump + /etc/glitchtip/env + the panel's database, as one tar,
#     encrypted with age to the public key set in the panel. Only the owner's
#     password manager has the private key: the box can't read its own copies;
#  3. written to OMV (temp name, then renamed), newest BACKUPS_KEPT kept;
#  4. platform_backup_last_success_timestamp_seconds pushed to both
#     VictoriaMetrics, only when all of it worked.
#
# Settings come from /etc/platform/backup.env, written by the panel.
#   /opt/platform/backup.sh
set -euo pipefail

ENV_FILE=${PLATFORM_BACKUP_ENV:-/etc/platform/backup.env}
STATE=${PLATFORM_STATE:-/var/lib/platform}
LOCAL=${PLATFORM_LOCAL:-/srv/glitchtip/backups}
GT_ENV=${GLITCHTIP_ENV_FILE:-/etc/glitchtip/env}
PANEL_DB=${PANEL_DB:-/var/lib/platform/panel.db}
COMPOSE=${COMPOSE:-docker compose -f /opt/glitchtip/compose.yaml}
OMV_ROOT=${OMV_ROOT:-/mnt/omv}

AGE_RECIPIENT="" BACKUP_DIR="" BACKUPS_KEPT=14 VM_URLS=""
# shellcheck disable=SC1090
[[ -f "$ENV_FILE" ]] && . "$ENV_FILE"

mkdir -p "$STATE"
result() {  # result ok|failed MESSAGE
  printf '%s %s %s\n' "$1" "$(date +%s)" "$2" > "$STATE/backup-last-result"
}
fail() { result failed "$*"; echo "backup: $*" >&2; exit 1; }

[[ -n "$AGE_RECIPIENT" ]] || fail "set the age public key in the panel (Settings) - backups are refused until then"

# 1. local dump
mkdir -p "$LOCAL"
chmod 700 "$LOCAL"
# shellcheck disable=SC2016 # expanded inside the container, from its own env
$COMPOSE exec -T postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$LOCAL/latest.dump.part" ||
  fail "pg_dump failed"
[[ -s "$LOCAL/latest.dump.part" ]] || fail "pg_dump wrote nothing"
mv "$LOCAL/latest.dump.part" "$LOCAL/latest.dump"
chmod 600 "$LOCAL/latest.dump"

# 2-3. encrypted copy on OMV. A plain folder at the share's path is this box's
# own small disk, so the share must be an actual mount point.
awk -v m="$OMV_ROOT" '$5 == m { found = 1 } END { exit !found }' /proc/self/mountinfo ||
  fail "the OMV share is not mounted at $OMV_ROOT - mount it in the panel, Settings -> Storage (local dump kept)"
# The folder the owner picked in Settings: made on the share the first time.
mkdir -p "$BACKUP_DIR" 2>/dev/null || true
[[ -d "$BACKUP_DIR" && -w "$BACKUP_DIR" ]] ||
  fail "OMV folder $BACKUP_DIR can't be made or written - does the share's user have write access? (local dump kept)"

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
cp "$LOCAL/latest.dump" "$stage/glitchtip.dump"
cp "$GT_ENV" "$stage/glitchtip.env"
sqlite3 "$PANEL_DB" ".backup '$stage/panel.db'" || fail "could not copy the panel database"

name="glitchtip-$(date -u +%Y%m%dT%H%M%SZ).tar.age"
tar -C "$stage" -cf - . | age -r "$AGE_RECIPIENT" -o "$BACKUP_DIR/$name.part" || fail "encrypting failed"
mv "$BACKUP_DIR/$name.part" "$BACKUP_DIR/$name"

# newest BACKUPS_KEPT stay (the UTC stamp in the name sorts by age)
shopt -s nullglob
all=("$BACKUP_DIR"/glitchtip-*.tar.age)
for ((i = 0; i < ${#all[@]} - BACKUPS_KEPT; i++)); do
  rm -f "${all[i]}"
  echo "backup: removed ${all[i]##*/}"
done

# 4. report
now=$(date +%s)
echo "$now" > "$STATE/backup-last-success"
for url in $VM_URLS; do
  curl -fsS -m 10 --data-binary "platform_backup_last_success_timestamp_seconds $now" \
    "$url/api/v1/import/prometheus" >/dev/null || echo "backup: could not report to $url" >&2
done
size=$(du -h "$BACKUP_DIR/$name" | cut -f1)
result ok "$name ($size)"
echo "backup ok: $name ($size)"
