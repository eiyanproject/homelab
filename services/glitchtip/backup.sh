#!/usr/bin/env bash
# Nightly GlitchTip database backup (HOME-20), run by glitchtip-backup.timer.
# Writes a pg_dump custom-format file, keeps the newest KEEP, and tells both
# monitoring stores when the last good backup finished.
#
#   /opt/glitchtip/backup.sh            # one backup now
set -euo pipefail

DIR=${BACKUP_DIR:-/srv/glitchtip/backups}
KEEP=${KEEP:-7}
COMPOSE=${COMPOSE:-docker compose -f /opt/glitchtip/compose.yaml}
METRIC_URLS=${METRIC_URLS:-http://192.168.0.201:8428 http://192.168.0.200:8428}

mkdir -p "$DIR"
chmod 700 "$DIR"
out="$DIR/glitchtip-$(date -u +%Y%m%dT%H%M%SZ).dump"
tmp="$out.partial"

# shellcheck disable=SC2016 # expanded inside the container, from its own env
$COMPOSE exec -T postgres sh -c 'pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc' > "$tmp"
[[ -s "$tmp" ]] || { rm -f "$tmp"; echo "backup: pg_dump wrote nothing" >&2; exit 1; }
mv "$tmp" "$out"
chmod 600 "$out"
echo "backup: $out ($(du -h "$out" | cut -f1))"

# Newest KEEP stay.
find "$DIR" -maxdepth 1 -name 'glitchtip-*.dump' -printf '%f\n' | sort -r | tail -n +"$((KEEP + 1))" \
  | while read -r old; do rm -f "$DIR/$old"; echo "backup: removed $old"; done

now=$(date +%s)
for url in $METRIC_URLS; do
  curl -fsS -m 10 --data-binary "glitchtip_backup_last_success_timestamp_seconds $now" \
    "$url/api/v1/import/prometheus" >/dev/null || echo "backup: could not report to $url" >&2
done
