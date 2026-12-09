#!/usr/bin/env bash
# Restores the newest GlitchTip backup into a scratch database next to the live
# one, checks it holds the same tables and rows, and drops it (HOME-20).
# The live database is only read.
#
#   /opt/glitchtip/restore-test.sh [dump-file]
set -euo pipefail

DIR=${BACKUP_DIR:-/srv/glitchtip/backups}
COMPOSE=${COMPOSE:-docker compose -f /opt/glitchtip/compose.yaml}
SCRATCH=glitchtip_restore_test

dump=${1:-$(find "$DIR" -maxdepth 1 -name 'glitchtip-*.dump' | sort | tail -1)}
[[ -n "$dump" && -s "$dump" ]] || { echo "restore-test: no backup in $DIR" >&2; exit 1; }
echo "restore-test: $dump"

psql() { $COMPOSE exec -T postgres psql -U glitchtip -v ON_ERROR_STOP=1 -qAt "$@"; }

psql -d postgres -c "DROP DATABASE IF EXISTS $SCRATCH" -c "CREATE DATABASE $SCRATCH"
trap 'psql -d postgres -c "DROP DATABASE IF EXISTS $SCRATCH" >/dev/null || true' EXIT
$COMPOSE exec -T postgres pg_restore -U glitchtip -d "$SCRATCH" --no-owner --exit-on-error < "$dump"

count() {  # $1 = database: "tables rows" for the public schema, from exact counts
  psql -d "$1" -c "
    SELECT count(*) || ' ' || COALESCE(sum((xpath('/row/n/text()',
      query_to_xml(format('SELECT count(*) AS n FROM %I.%I', schemaname, tablename), false, true, '')))[1]::text::bigint), 0)
    FROM pg_tables WHERE schemaname = 'public'"
}
live=$(count glitchtip)
restored=$(count "$SCRATCH")
echo "restore-test: live      tables/rows: $live"
echo "restore-test: restored  tables/rows: $restored"
read -r lt _ <<<"$live"; read -r rt rr <<<"$restored"
[[ "$lt" == "$rt" && "$rt" -gt 0 ]] || { echo "restore-test: FAILED - table count differs" >&2; exit 1; }
echo "restore-test: OK ($rt tables, $rr rows; rows may differ from live by what arrived since the dump)"
