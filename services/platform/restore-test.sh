#!/usr/bin/env bash
# Restores the local copy of the newest GlitchTip dump into a scratch database
# next to the live one, checks it holds the same tables, and drops it. The live
# database is only read. (A full restore from the encrypted OMV copy needs the
# owner's private key: rehearsed by hand, docs/PLATFORM.md.)
#
#   /opt/platform/restore-test.sh [dump-file]
set -euo pipefail

STATE=${PLATFORM_STATE:-/var/lib/platform}
LOCAL=${PLATFORM_LOCAL:-/srv/glitchtip/backups}
COMPOSE=${COMPOSE:-docker compose -f /opt/glitchtip/compose.yaml}
SCRATCH=glitchtip_restore_test

mkdir -p "$STATE"
result() { printf '%s %s %s\n' "$1" "$(date +%s)" "$2" > "$STATE/restore-test-last-result"; }
fail() { result failed "$*"; echo "restore-test: $*" >&2; exit 1; }

dump=${1:-$LOCAL/latest.dump}
[[ -s "$dump" ]] || fail "no local backup yet - run a backup first"
echo "restore-test: $dump"

psql() { $COMPOSE exec -T postgres psql -U glitchtip -v ON_ERROR_STOP=1 -qAt "$@"; }

psql -d postgres -c "DROP DATABASE IF EXISTS $SCRATCH" -c "CREATE DATABASE $SCRATCH" || fail "could not make the scratch database"
trap 'psql -d postgres -c "DROP DATABASE IF EXISTS $SCRATCH" >/dev/null || true' EXIT
$COMPOSE exec -T postgres pg_restore -U glitchtip -d "$SCRATCH" --no-owner --exit-on-error < "$dump" || fail "pg_restore failed"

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
[[ "$lt" == "$rt" && "$rt" -gt 0 ]] || fail "table count differs (live $lt, restored $rt)"
result ok "$rt tables, $rr rows"
echo "restore-test OK: $rt tables, $rr rows"
