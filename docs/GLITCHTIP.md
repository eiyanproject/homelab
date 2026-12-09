# GlitchTip (HOME-19, HOME-20)

CT 118 `glitchtip` on eiyan2, `http://192.168.0.118:8000`, LAN only.
GlitchTip 7 (one process: web, task worker, scheduler) + PostgreSQL 17 +
Valkey, in Docker, from `services/glitchtip/compose.yaml`. The apps send to it
with the ordinary Sentry SDKs (`sentry-sdk`, the `sentry` crate, `sentry-go`):
same DSN format, no code change to move to Sentry later.

Memory: about 300 MiB for the web process at idle, 60 MiB PostgreSQL, 5 MiB
Valkey (measured on a local run, 2026-12-09); the CT is capped at 1 GiB.

## Install / update

```bash
scripts/tofu.sh --yes                 # CT 118
scripts/ansible.sh glitchtip          # check
scripts/ansible.sh glitchtip --yes
```

Secrets (`SECRET_KEY`, the database password) are generated inside the CT on
the first run and never leave it. Updating GlitchTip = change the image tag
and digest in `compose.yaml`, run the playbook again.

## First login

Sign-up is off. Make your account inside the CT:

```bash
pct exec 118 -- docker compose -f /opt/glitchtip/compose.yaml exec web ./manage.py createsuperuser
```

Then open `http://192.168.0.118:8000`, create the organization and one
project per app, and put each project's DSN in that app's own `.env` as
`SENTRY_DSN` (record it in that system's ENDPOINTS, by location).

## Monitoring

`/metrics` (django-prometheus) is on. Register it on both mon LXCs, from each
node's homelab-monitoring checkout:

```bash
# on eiyan
./scripts/register-service.sh --ctid 201 --service glitchtip --target 192.168.0.118:8000 --yes
# on eiyan2
./scripts/register-service.sh --ctid 200 --service glitchtip --target 192.168.0.118:8000 --yes
```

`up{service="glitchtip"}` is the health check. Container logs go to journald
(Docker's log driver) and ship with the guest's rsyslog.

## New errors to the phone (ntfy)

GlitchTip → project → **Alerts** → add an alert ("a new issue", or a count in
a time window) with a **Webhook** recipient. ntfy turns GlitchTip's JSON into a
message with a template in the URL (ntfy 2.11 or newer):

```
https://<ntfy host>/<topic>?tpl=1&t=GlitchTip&m={{.text}}&auth=<base64 of "Bearer <ntfy token>">
```

`<ntfy host>`, `<topic>` and the token: the same ones homelab-monitoring's
alerting uses (`NTFY_URL`, `NTFY_TOKEN` in the mon LXC's `.env`). Make the
`auth` value with `printf 'Bearer %s' "$TOKEN" | base64 -w0 | tr -d '='`.
Then trigger a test error and check it reaches the phone.

## Backups (HOME-20)

`glitchtip-backup.timer` runs `/opt/glitchtip/backup.sh` nightly at 02:30:
a `pg_dump` (custom format) into `/srv/glitchtip/backups`, the newest 7 kept,
and `glitchtip_backup_last_success_timestamp_seconds` pushed to both
VictoriaMetrics. Alert idea for homelab-monitoring:
`time() - glitchtip_backup_last_success_timestamp_seconds > 172800`.

The copy is **on the CT only** until the lab decides where backups go
(Homelab vault: `Improvements/Where backups go`). Then copy
`/srv/glitchtip/backups` there.

**Restore test** (only reads the live database):

```bash
pct exec 118 -- /opt/glitchtip/restore-test.sh
```

It restores the newest dump into a scratch database, compares the tables, and
drops it. Record each run:

| Date | Where | Result |
|---|---|---|
| 2026-12-09 | local Docker run of this compose file, before deploy | OK: 220 tables, 531 rows restored, matching live |
