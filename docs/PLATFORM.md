# The platform box (CT 117)

One Alpine container, CT 117 `platform` on eiyan2 (4 cores, 3 GiB RAM,
512 MiB swap, 16 GB disk), runs the **self-hosted GitHub Actions runner** and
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

The disk was 12 GB until 2026-12-13, when one catalog-api run (pinned Rust
toolchain 0.8 GB, crate sources 0.4 GB, build plus coverage build 5-6 GB)
pushed free space under the upper floor and the guard stopped the job. It was
grown on the host with `pct resize 117 rootfs 16G` (online, no data lost);
`create-lxc.sh` makes new ones at 16 GB but never resizes an existing CT. On
16 GB that run used 6.5 GB at its peak (free space 11.0 GB down to 4.4 GB,
sampled every 15 s), so it fits one such run at a time, not two Rust jobs at
once.

## Set it up

Hand steps first (once):

1. **OMV share** (can wait until after the install). A Proxmox storage on all
   nodes, NFS or CIFS (Datacenter → Storage → Add). The scripts bind it into
   the box themselves; see [the OMV share](#the-omv-share).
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
`--recreate` is only for a CT 117 that OpenTofu made before 2026-12-10
(unprivileged): see [making it privileged](#making-an-old-ct-117-privileged).

It runs the host scripts in order, skipping each step that is already done,
so after a failure it is run again and carries on where it stopped:

| Step | What runs |
|---|---|
| 0 push access | only if the checkout can't push yet: makes `/root/.ssh/homelab_deploy`, shows its public half to add in GitHub (Deploy keys, write access), waits for Enter. OpenTofu pushes its encrypted state |
| 1 host tools | `setup-host.sh --yes` (OpenTofu, Ansible, Proxmox token, Alpine template) |
| 2 GitHub token | asks for it without echo, saves `GH_RUNNER_PAT` in `/etc/homelab/secrets.env` |
| 3 the CT | `pct create` on eiyan2 (checks the space first): **privileged**, `nesting=1,mount=cifs`, 4 cores, 3 GiB + 512 MiB swap, 16 GB on local-lvm, `192.168.0.117`, on at boot; firewall input DROP except 8000 and 8080 from 192.168.0.0/24. On later runs it only checks the features are still there |
| 4 install | `ansible.sh platform --yes` (snapshot first; Docker, `cifs-utils`, GlitchTip, runner image, panel), then waits for `/readyz`. The role adds a boot service, `cgroup-delegate`, that hands the cgroup v2 controllers down inside the LXC; without it Docker can't set memory limits (`memory.max: no such file`) |
| 5 panel login | asks for a password (12 characters or more), runs `platform-panel adduser`, which prints the TOTP key once: add it to the authenticator app |
| 6 host-timer key | `platform-panel addkey --name host-timer --actions runner_repos`, saved as `PLATFORM_READ_KEY` without showing it (made again if the panel no longer has it) |
| 7 runner tokens | `runner-token.sh --install-timer --yes` |

Each of those scripts also runs on its own, with the same plan-then-`--yes`.

**Why pct and not OpenTofu.** The panel mounts the OMV share itself, like
the video editor does, and an unprivileged LXC can't mount CIFS. On a
privileged CT Proxmox lets only root@pam change feature flags, never an API
token, so OpenTofu can't make this one. `tofu/host-guests.tf` lists it so
the Ansible inventory still has it, and `import-guests.sh` leaves it alone.
Everything inside the CT runs in Docker, so a CI job still has Docker's
walls around it; the CT is privileged only towards the node.

**Capabilities.** LXC's Alpine config and Proxmox's privileged config drop
`mknod` and `audit_write` from the CT's root, and Docker gives every
container both, so no container would start ("unable to apply caps").
`create-lxc.sh` writes `lxc.cap.drop:` (clear) and then
`lxc.cap.drop: ipc_owner mac_admin mac_override sys_module sys_nice sys_pacct sys_rawio sys_resource sys_time sys_tty_config syslog wake_alarm`
into `/etc/pve/nodes/eiyan2/lxc/117.conf` on every run (restarting the CT
when that changes): those two come back, everything else stays dropped and
AppArmor stays on.

### The OMV share

Set in the panel, not on the host: **Settings → Unlock changes → Storage**,
the same as the video editor's shares.

| Field | |
|---|---|
| Share address | `\\192.168.0.100\<share>` (or `//host/share/sub/folder`) |
| Username, password | an OMV user with write access to that share. The password is kept in the panel's database (mode 600) and never shown again; blank keeps the stored one |
| Domain, extra options | usually empty; options such as `vers=3.0` |
| Mount when the panel starts | on by default |

**Test without saving** mounts it read-only somewhere else, lists it and
unmounts. **Save share**, then **Mount** (Settings or Status). The panel runs
`mount -t cifs` itself at `/mnt/omv`, with the credentials in a 0600 file
that is removed right after; then it makes `backups/` and
`glitchtip/uploads/` and restarts GlitchTip so it writes to the share.

The backup and uploads folders (Settings → Backups, GlitchTip) are folders
on that share, typed the way the NAS shows them: `server/backups`,
`/HDD3/server/backups` and `\\192.168.0.100\HDD3\server\backups` all mean
the same folder. The first backup makes the folder if it isn't there.

Three states, on Status and Settings: **not connected yet**, **connected**,
**offline** (with the mount error and when). It tries once when the panel
starts (if auto-mount is on) and when you press Mount / Reconnect. Nothing
retries in the background, so a sleeping NAS stays asleep. An API key with
`share_mount` can press the button too.

The panel and `backup.sh` count the share only if `/mnt/omv` is a mount
point. A plain folder there is the box's own disk, so backups are refused
(the local dump is kept) until the share is mounted.

### Making an old CT 117 privileged

A CT 117 that OpenTofu made is unprivileged. `create-lxc.sh` and
`update-lxc.sh` stop and say so. On eiyan2:

```bash
/home/scripts/homelab/scripts/create-lxc.sh --recreate --yes
```

It stops and destroys CT 117, drops it from the OpenTofu state
(`tofu.sh --forget 'module.guest["platform"]' --yes`, which commits the
state and touches no guest), then carries on as a new install. Lost with the
old CT: GlitchTip's data, the panel login (step 5 asks again, with a new
TOTP key) and its API keys (step 6 makes the host-timer key again). The
runners register again on their own.

Open `http://192.168.0.117:8080`, log in, **Settings → Unlock changes**: the
Storage section above, then put the `age1...` public key in, check the repo
list, save. Backups are refused
until the key is set.

GlitchTip's first account (sign-up is off):

```bash
pct exec 117 -- docker compose -f /opt/glitchtip/compose.yaml exec web ./manage.py createsuperuser
```

Then `http://192.168.0.117:8000`: the organization, one project per app, and
each project's DSN in that app's own `.env` as `SENTRY_DSN`.

**Command Center's key**, when Command Center gets its side:

```bash
pct exec 117 -- /usr/local/bin/platform-panel addkey --name command-center \
  --actions read,backup_now,restore_test,cleanup_now,runner_pause,runner_resume
```

Turning it off: until the Keys page exists, run `pct exec 117 -- sqlite3
/var/lib/platform/panel.db "UPDATE api_keys SET enabled = 0 WHERE name = 'command-center'"`
(`enabled = 1` turns it back on).

**Development: Claude's command key** (until the security phase). With
`platform_dev_exec: true` (Ansible default for now) the panel answers
`POST /api/v1/dev/exec` with `{"cmd": "...", "timeout_s": 60}`: the command
runs as root on the box and the answer carries its exit code and output (at
most 1 MiB, 30 minutes). Only a key with `dev_exec` may call it, never a
browser session; each command is in the audit log. Made once:

```bash
pct exec 117 -- /usr/local/bin/platform-panel addkey --name claude-dev --actions read,dev_exec
```

The key goes in `homelab/.dev-panel-key` on the owner's PC (git-ignored).
**Security phase:** set `platform_dev_exec: false`, run `update-lxc.sh`, and
turn the key off as above.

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
| POST | `/api/v1/actions/runner_pause`, `runner_resume`, `share_mount` | a key with that action |
| GET | `/api/v1/share` | `read`: address, user, `has_password`, state; never the password |
| PUT | `/api/v1/share` | the owner, unlocked (a blank `password` keeps the stored one; `clear_password` forgets it) |
| POST | `/api/v1/share/test` | the owner, unlocked: tries the body without saving it |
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

Nothing is pinned: every update run takes the newest of everything. The
runner (the newest actions/runner release, checked against GitHub's SHA-256)
on the newest Ubuntu LTS (`ubuntu:latest`, as GitHub's own runners; setup-python only ships builds for Ubuntu, and they run only from `/opt/hostedtoolcache`, set as `AGENT_TOOLSDIRECTORY`), GlitchTip `latest`, Valkey, Postgres
17.x (it stays on 17: a new major needs a data migration), Go, and the
Alpine packages (`apk upgrade`). To update, from the host

```bash
scripts/update-lxc.sh          # what is new on GitHub, what the role would change
scripts/update-lxc.sh --yes    # pull, snapshot pre-ansible-<UTC>, apply, wait for /readyz, run scripts/smoke.sh
```

It runs `scripts/ansible.sh platform` (check mode, or `--yes`), which can also
be run on its own.

**An update never shares the disk with a CI job** (the 16 GB disk holds one
or the other). Before changing anything the role runs
`/opt/platform/runners.sh drain`: the runners' pause flag goes on, an idle
runner stops at once, a running job finishes first (the job worker,
`Runner.Worker`, is what marks it busy). It waits up to 60 minutes; past that
it puts the runners back and stops the update before anything changed - run it
again later. Then the nightly clean-up runs (old CI images, stopped containers,
build cache over 2 GB), the update itself, the restarts, and last
`runners.sh resume`. A pause the owner or the disk guard set before the update
stays; only the update's own pause is lifted. Measured 2026-12-11: idle 7.0 GB
free, the heaviest sample job (TypeScript) down to 3.7 GB, the guard's floor
2.5 GB.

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
