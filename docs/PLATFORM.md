# The platform box (CT 117)

One Alpine container, CT 117 `platform` on eiyan2 (4 cores, 3 GiB RAM,
512 MiB swap, 12 GB disk), runs the **self-hosted GitHub Actions runner** and
**GlitchTip** on one Docker engine, plus a **control panel** on `:8080`.
Design: [the spec](superpowers/specs/2026-12-09-platform-box-design.md).

| Part | Where | What |
|---|---|---|
| Panel | `http://192.168.0.117:8080` | Status, Settings, actions, JSON API `/api/v1/`, `/healthz`, `/readyz`, `/metrics` |
| GlitchTip | `http://192.168.0.117:8000` | Error tracking for the apps (Sentry SDKs), its own `/metrics` |
| Runner | no port | One ephemeral container per job, per repo; dials out to GitHub |
| Backups | `/mnt/omv/backups` (OMV share) | Nightly, encrypted with `age`; the box can't read them |

Both ports are LAN only (CT firewall: 8000 and 8080 from 192.168.0.0/24,
everything else dropped).

**Accepted risk:** jobs get the Docker socket, so a job is root on the box and
can reach GlitchTip's data. Only the owner's repos register, and a public repo
that registers must have *Settings → Actions → General → Require approval for
all outside collaborators* on, so a fork's pull request can't run here.

## What runs on the box

| Service (OpenRC) | What |
|---|---|
| `docker` | One engine. Logs to syslog (rsyslog ships them); build cache trimmed above 2 GB |
| `platform-panel` | The panel (Go, one binary, built on the box from `services/panel/`) |
| `glitchtip` | `docker compose` of GlitchTip 7, PostgreSQL 17, Valkey (`/opt/glitchtip/compose.yaml`), all labelled `homelab.part=glitchtip` |
| `gh-runner.<owner>__<repo>` | One per repo in the panel's settings; the panel creates and removes them. Each job container is labelled `homelab.part=ci` and capped (memory, CPUs: panel settings) |
| `crond` | `backup.sh` and `cleanup.sh` at the times in the panel (it writes their crontab block) |

**The panel owns the settings** (SQLite, `/var/lib/platform/panel.db`).
Ansible installs; it never overwrites a setting. The panel writes the files
the services read: the event-days block in `/etc/glitchtip/env`,
`/opt/glitchtip/.env` (uploads folder), the crontab block,
`/etc/platform/backup.env`, `/etc/platform/cleanup.env`,
`/etc/gh-runner/<owner>__<repo>.env`. If a restart after a change fails, the
old files come back and the old settings stay.

**Disk guard** (in the panel, every 30 s, on `/`): under the upper floor
(2.5 GB) it pauses the runners and cleans up CI images; under the lower floor
(1.5 GB) it also kills every running CI container. Runners start again after
5 minutes above the upper floor, unless the owner paused them. It never
touches GlitchTip's containers. A free-space reading that fails counts as low.

## Set it up

Hand steps first (once):

1. **OMV share** (can wait until after the install). A Proxmox storage on all
   nodes, NFS or CIFS (Datacenter → Storage → Add). uid 100000 is root inside
   the unprivileged CT, so that uid must be able to write:
   - NFS: export with `rw,all_squash,anonuid=100000,anongid=100000`, or
     without `all_squash` `platform-mount.sh` chowns the folders to 100000.
   - CIFS can't change owners; the storage's mount options fix one owner for
     every file. `platform-mount.sh` checks uid 100000 can write and, if not,
     prints the option to add (`pvesm set <ID> --options
     uid=100000,gid=100000,file_mode=0770,dir_mode=0770`); it never changes
     the storage itself.
2. **age key pair** (on any machine with `age`): `age-keygen -o platform-backup.key`.
   The private key file goes into the password manager and nowhere else; the
   public key (`age1...`, printed by `age-keygen`) goes into the panel later.
3. **GitHub token** for runner registration: GitHub → Settings → Developer
   settings → Fine-grained tokens. Owner eiyanproject; only the repos the
   runner serves; permission **Administration: Read and write**, nothing
   else. `create-lxc.sh` asks for it.
Then, on the node the box goes on (eiyan2), as root. The repo is public, so
the script comes down on its own and makes the checkout in
`/home/scripts/homelab` itself:

```bash
mkdir -p /home/scripts/homelab && cd /home/scripts/homelab
curl -fsSLO https://raw.githubusercontent.com/eiyanproject/homelab/main/scripts/create-lxc.sh
bash create-lxc.sh          # what is done, what it would do; changes nothing
bash create-lxc.sh --yes    # do the missing steps
```

Later runs use the checkout's copy: `/home/scripts/homelab/scripts/create-lxc.sh --yes`.
`--omv-storage <ID>` binds the OMV share in the same run; without it, step 4
waits for `platform-mount.sh`.

It runs the host scripts in order, skipping each step that is already done,
so after a failure it is run again and carries on where it stopped:

| Step | What runs |
|---|---|
| 0 push access | only if the checkout can't push yet: makes `/root/.ssh/homelab_deploy`, shows its public half to add in GitHub (Deploy keys, write access), waits for Enter. OpenTofu pushes its encrypted state |
| 1 host tools | `setup-host.sh --yes` (OpenTofu, Ansible, Proxmox token, Alpine template) |
| 2 GitHub token | asks for it without echo, saves `GH_RUNNER_PAT` in `/etc/homelab/secrets.env` |
| 3 the CT | `tofu.sh --target 'module.guest["platform"]' --yes` (only this guest; checks the space on eiyan2 first) |
| 4 OMV share | only with `--omv-storage <ID>`: `platform-mount.sh --storage <ID> --yes` (binds `<ID>/platform` at `/mnt/omv`, reboots the CT). Otherwise later: [by hand](#bind-the-omv-share-by-hand) or with the same script |
| 5 install | `ansible.sh platform --yes` (snapshot first; Docker, GlitchTip, runner image, panel), then waits for `/readyz`. The role adds a boot service, `cgroup-delegate`, that hands the cgroup v2 controllers down inside the LXC; without it Docker can't set memory limits (`memory.max: no such file`) |
| 6 panel login | asks for a password (12 characters or more), runs `platform-panel adduser`, which prints the TOTP key once: add it to the authenticator app |
| 7 host-timer key | `platform-panel addkey --name host-timer --actions runner_repos`, saved as `PLATFORM_READ_KEY` without showing it |
| 8 runner tokens | `runner-token.sh --install-timer --yes` |

Each of those scripts also runs on its own, with the same plan-then-`--yes`.

The panel and `backup.sh` count the share only if `/mnt/omv` is a mount
point. A plain folder there is the box's own disk, so the Status page shows
"not mounted" and backups are refused (the local dump is kept) until the
share is bound.

### Bind the OMV share by hand

On **eiyan2** (the node CT 117 is on), as root. Proxmox already mounts the
storage on every node at `/mnt/pve/<ID>`; replace `<ID>` with its storage ID
(`pvesm status` lists it). `scripts/platform-mount.sh --storage <ID> --yes`
does the same steps, if you'd rather.

**1. The box's folders on the share.** GlitchTip's uploads folder must exist
before GlitchTip starts, or Docker makes an empty one on the CT's own disk.

```bash
mkdir -p /mnt/pve/<ID>/platform/backups /mnt/pve/<ID>/platform/glitchtip/uploads
```

**2. Let the CT write there.** The CT is unprivileged: its root is uid
100000 on the host, so it can't write to folders owned by the host's root.

- **CIFS:** ownership is fixed when the share is mounted, and `chown` does
  nothing. Give the storage mount options, then let Proxmox mount it again
  (it does within a minute). This changes the owner for everything else that
  uses this storage too; the host's root can still write.

  ```bash
  pvesm set <ID> --options uid=100000,gid=100000,file_mode=0770,dir_mode=0770
  umount /mnt/pve/<ID>     # on every node that has it mounted
  ```

  The OMV user in the storage's credentials needs write access to the share
  as well.
- **NFS:** export it from OMV with `all_squash,anonuid=100000,anongid=100000`,
  or hand the folder over: `chown -R 100000:100000 /mnt/pve/<ID>/platform`.

Check it, as the CT's root would write (prints `writable`):

```bash
setpriv --reuid=100000 --regid=100000 --clear-groups \
  sh -c 'touch /mnt/pve/<ID>/platform/backups/.probe && rm /mnt/pve/<ID>/platform/backups/.probe && echo writable'
```

**3. Bind it into the CT and restart it.**

```bash
pct set 117 -mp0 /mnt/pve/<ID>/platform,mp=/mnt/omv
pct reboot 117
```

**4. Check from inside** (prints the mount line, then `writable`):

```bash
pct exec 117 -- sh -c 'grep " /mnt/omv " /proc/self/mountinfo && touch /mnt/omv/backups/.probe && rm /mnt/omv/backups/.probe && echo writable'
```

The panel's Status page then shows the share as mounted.

Open `http://192.168.0.117:8080`, log in, **Settings → Unlock changes**, put
the `age1...` public key in, check the repo list, save. Backups are refused
until the key is set.

GlitchTip's first account (sign-up is off):

```bash
pct exec 117 -- docker compose -f /opt/glitchtip/compose.yaml exec web ./manage.py createsuperuser
```

Then `http://192.168.0.117:8000`: the organization, one project per app, and
each project's DSN in that app's own `.env` as `SENTRY_DSN`.

**Command Center's key**, when Command Center gets its side:

```bash
pct exec 117 -- platform-panel addkey --name command-center \
  --actions read,backup_now,restore_test,cleanup_now,runner_pause,runner_resume
```

Turning it off: until the Keys page exists, run `pct exec 117 -- sqlite3
/var/lib/platform/panel.db "UPDATE api_keys SET enabled = 0 WHERE name = 'command-center'"`
(`enabled = 1` turns it back on).

### Monitoring

Register both on both mon LXCs, from each node's homelab-monitoring checkout:

```bash
# on eiyan
./scripts/register-service.sh --ctid 201 --service platform  --target 192.168.0.117:8080 --yes
./scripts/register-service.sh --ctid 201 --service glitchtip --target 192.168.0.117:8000 --yes
# on eiyan2
./scripts/register-service.sh --ctid 200 --service platform  --target 192.168.0.117:8080 --yes
./scripts/register-service.sh --ctid 200 --service glitchtip --target 192.168.0.117:8000 --yes
```

The alert rules (platform not responding, GlitchTip down, backup not run,
disk guard tripped, runner offline) and the `/readyz` SLO panel live in
homelab-monitoring.

### New errors to the phone (ntfy)

GlitchTip → project → **Alerts** → add an alert with a **Webhook** recipient.
ntfy turns GlitchTip's JSON into a message with a template in the URL (ntfy
2.11 or newer):

```
https://<ntfy host>/<topic>?tpl=1&t=GlitchTip&m={{.text}}&auth=<base64 of "Bearer <ntfy token>">
```

`<ntfy host>`, `<topic>` and the token: the ones homelab-monitoring's alerting
uses (`NTFY_URL`, `NTFY_TOKEN` in the mon LXC's `.env`). Make the `auth` value
with `printf 'Bearer %s' "$TOKEN" | base64 -w0 | tr -d '='`. Trigger a test
error and check it reaches the phone within 5 minutes.

## The API

JSON, `Authorization: Bearer <key>`. Errors: `{"error":{"code":"...","message":"..."}}`.

| Method | Path | Who |
|---|---|---|
| GET | `/api/v1/status` | `read` |
| GET | `/api/v1/settings` | `read` |
| PUT | `/api/v1/settings` | the owner, unlocked (fields left out keep their value; an unknown field is 400) |
| GET | `/api/v1/runner/repos` | `read` or `runner_repos` |
| GET | `/api/v1/backups`, `/api/v1/audit?days=30` | `read` |
| POST | `/api/v1/actions/backup_now`, `restore_test`, `cleanup_now` | a key with that action; answers 202 and runs in the background (409 if already running) |
| POST | `/api/v1/actions/runner_pause`, `runner_resume` | a key with that action |
| POST | `/api/v1/actions/restart/{glitchtip,runners,panel}` | a key with `restart` |

Every action is in the audit log with who called it.

## Jobs

| Job | When | Depends on | How a failure shows |
|---|---|---|---|
| Backup (`/opt/platform/backup.sh`) | daily, panel setting (02:30) | GlitchTip's PostgreSQL, OMV mounted, the age key set | Status page "Last backup run"; alert "platform backup has not run" after 2 days |
| Clean-up (`/opt/platform/cleanup.sh`) | daily, panel setting (03:30) | Docker | Status page "Clean-up" |
| Restore test (`/opt/platform/restore-test.sh`) | by hand or from Command Center | a local dump | Status page "Restore test" |
| Disk guard | every 30 s | free-space reading | `platform_disk_guard_trips_total`; alert "CI disk guard tripped" |
| Runner tokens (`homelab-runner-token.timer` on the host) | every 30 min | `GH_RUNNER_PAT`, `PLATFORM_READ_KEY`, the panel | runner shows offline in GitHub; alert "runner offline" |

## Backups and restore

Nightly: `pg_dump` of GlitchTip, `/etc/glitchtip/env` and the panel's
database, as one tar encrypted with `age` to the public key in the panel,
written to OMV under a temp name and renamed. The newest 14 stay on OMV
(setting); the newest dump also stays on the box unencrypted
(`/srv/glitchtip/backups/latest.dump`) for the restore test.
`platform_backup_last_success_timestamp_seconds` goes to both VictoriaMetrics.

OMV's data disks are separate physical drives, so a copy there survives a
broken thin pool or a broken CT. For protection against the box deleting its
own backups, turn on OMV's own snapshots of the share (optional, in OMV).

**Full restore** (RPO 1 day, RTO 1 hour):

1. A fresh CT: `scripts/create-lxc.sh --yes`. The login it makes is
   temporary: restoring `panel.db` below brings back the old login and keys
   (the host's `PLATFORM_READ_KEY` matches them again).
2. On a machine with the private key: `age -d -i platform-backup.key
   glitchtip-<stamp>.tar.age | tar -xf -` gives `glitchtip.dump`,
   `glitchtip.env`, `panel.db`.
3. Copy them into the CT (`pct push`), then: stop the panel and GlitchTip
   (`rc-service platform-panel stop`, `rc-service glitchtip stop`); put
   `panel.db` at `/var/lib/platform/panel.db` and `glitchtip.env` at
   `/etc/glitchtip/env` (mode 600); `rc-service glitchtip start`; restore
   the dump with `docker compose -f /opt/glitchtip/compose.yaml exec -T
   postgres pg_restore -U glitchtip -d glitchtip --clean --if-exists
   --no-owner < glitchtip.dump`; `rc-service platform-panel start`.

## Update and roll back

Versions are pinned in git (runner, GlitchTip by digest, Go, packages from
Alpine). To update: change the pin, push, then from the host

```bash
scripts/update-lxc.sh          # what is new on GitHub, what the role would change
scripts/update-lxc.sh --yes    # pull, snapshot pre-ansible-<UTC>, apply, wait for /readyz
```

It runs `scripts/ansible.sh platform` (check mode, or `--yes`), which can also
be run on its own.

`--yes` prints the `pct rollback 117 pre-ansible-<UTC>` command; the newest 3
of those snapshots are kept. Routine: base and platform playbooks once a
month; critical and high security fixes within 14 days.

## Targets and how to read them

- Availability: best effort. SLO: `/readyz` 99 % over 30 days (Grafana,
  services dashboard).
- RPO 1 day, RTO 1 hour.
- Panel pages under 1 s at p95 (`platform_http_request_duration_seconds`);
  the Samples run under 15 minutes on this box.
- Success: the share of CI runs that ran here rather than on GitHub's runners
  (GitHub → Actions, filter by runner), and a new GlitchTip issue reaching the
  phone within 5 minutes.

## Rehearsals before calling it live

| # | Rehearsal | Date | Result |
|---|---|---|---|
| 1 | Reboot eiyan2: the box comes back, a job runs, GlitchTip takes an event | | |
| 2 | Update and roll back: a playbook run with its snapshot, then `pct rollback` | | |
| 3 | Restore: a fresh CT, the newest OMV backup decrypted with the key, GlitchTip back with its issues | | |
| 4 | Disk full: a sample job writes until the guard trips; GlitchTip keeps taking events | | |
| 5 | OMV down: stop the share; the backup fails and alerts, nothing else breaks | | |

## Adding a repo to the runner

Panel → Settings → Unlock → add `owner/name` to the repo list → save. Give the
GitHub token access to that repo. The host timer pushes its registration token
within 30 minutes (or run `scripts/runner-token.sh --yes`).

## Updating the runner

GitHub stops sending jobs to a runner that falls too far behind, so the runner
updates itself in place. To bake a new version into the image: change
`RUNNER_VERSION`/`RUNNER_SHA256` in `services/runner/Dockerfile` and
`platform_runner_version` in `ansible/roles/platform/defaults/main.yml`, then
run the playbook.
