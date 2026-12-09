# Platform box: runner + GlitchTip in one container, with a control panel

Date: 2026-12-09. Status: **approved by the owner 2026-12-09.**
Replaces the two-container layout (CT 117 runner, CT 118 GlitchTip) that is on
`main` but was never deployed. Closes the gaps in the requirements check
(Requirements Checklist vault, `Systems/homelab.md`, 50 %), item by item; the
IDs in brackets point at that report.

## Why

- **Disk is the limit.** eiyan2's thin pool has 43 GB free and its guests
  are already promised about 160 GB on a 130 GB pool. The old layout asked for
  52 GB of limits. The owner wants the smallest footprint that still works.
- **One box is simpler** to deploy, back up and look after than two.
- The owner wants to **change its settings without SSH**, from a page, and
  later **from Command Center through an API**.

## Goals

- One Alpine container on eiyan2 runs the GitHub Actions runner and GlitchTip,
  in **one Docker engine**, with a **12 GB disk limit**.
- A small control panel (one Go binary) shows the box's state and changes its
  own settings; everything it can do is also an API.
- Command Center can read the box and run a **named list** of actions with its
  own key, which the owner can switch off.
- Backups leave the thin pool (OMV over NFS), encrypted.
- It is monitored and alerts like every other service.

## Non-goals

- The panel doesn't manage the cluster: no Proxmox storage, no other guests,
  no OMV settings. That stays in Command Center and the Proxmox UI.
- No multi-user accounts: one owner login, plus API keys.
- No public hostname. LAN only.
- Outline (HOME-21..23) is not part of this box.
- Command Center's side (its pages or actions that call this API) is a later
  ticket in Command Center's own project; this design only provides the API
  and its key.

## Anti-goals (a failure even if it works)

- A CI job fills the disk and **GlitchTip's database stops**.
- A setting changed in the panel is **silently undone** by the next Ansible run.
- Command Center's key can do something the owner didn't list for it.
- A secret shows up in a page, a log line, the API or git.

## Constraints

- Alpine has no systemd and no journald: services run under OpenRC
  (`supervise-daemon` restarts them), timers are `crond` entries, and Docker
  logs go to syslog.
- An unprivileged CT can't mount NFS itself. The host mounts the share and
  binds a folder in. Bind mounts can only be set by `root@pam`, so the
  OpenTofu API token can't add them: the host script does (`pct set`), and
  OpenTofu ignores mount points.
- Docker on ext4 / LVM-thin can't cap a container's disk use
  (`--storage-opt size` needs xfs with project quotas). Disk safety comes
  from the guard below, not from Docker.
- House rules (`CLAUDE.md`): plan until `--yes`, pinned versions at least two
  weeks old, every address and key in `docs/ENDPOINTS.md`, no secret in git.

## Approaches

**The panel**

| | Trade-off | |
|---|---|---|
| **Go, one binary** | about 15 MB of disk and RAM; same language as Command Center, so its login (password + TOTP + step-up + throttle, `command-center/internal/auth`) and SQLite store pattern are copied, not rewritten | **chosen** |
| Python (FastAPI) | 80-120 MB on Alpine, a new stack | dropped |
| Portainer / Cockpit | controls Docker only, not backup/OMV/retention/runner; its API can't be scoped for Command Center | dropped |

**Keeping CI and GlitchTip apart**

| | Trade-off | |
|---|---|---|
| **One shared Docker, with limits** | simplest: one engine, one disk. A job can't be disk-capped by Docker here, so a guard does it. **Jobs get the Docker socket, so a job can reach GlitchTip's containers** (accepted, see Security) | **chosen by the owner** ("setting up a separate volume later is funky") |
| Second Docker engine for CI | CI on its own capped disk, jobs can't see GlitchTip; one more service, and a second mount point (created by OpenTofu, not by hand) | not chosen |
| Sysbox / rootless Docker | strongest per-job isolation; not packaged for Alpine, awkward in an LXC | dropped |

## The container

| | Value | Why |
|---|---|---|
| CT | **117 `platform`**, eiyan2, `192.168.0.117` | eiyan2 has the RAM; 117 is free. CT 118 is removed from `tofu/guests.tf` |
| OS | Alpine, latest stable at least two weeks old | about 50 MB instead of about 500 MB for Debian |
| Cores | 4 | CI builds; GlitchTip needs little |
| Memory | 3 GiB, swap 512 MiB | GlitchTip 370 MiB measured + Docker 60 + panel 15 + one job up to 2 GiB |
| Disk | **12 GB**, one root disk | budget below |
| Features | `nesting=1`, `keyctl=1` (Docker in an unprivileged CT) | |
| Mount | `mp0`: host `/mnt/pve/omv-homelab/platform` → `/mnt/omv` | backups and uploads; set by the host script |

**Disk budget [PERF-03, PERF-04]**

| Part | Size |
|---|---|
| Alpine + Docker engine + panel | about 0.4 GB |
| GlitchTip images (web 953 MB, PostgreSQL 439 MB, Valkey 60 MB) | 1.45 GB |
| Runner image | about 0.8 GB |
| GlitchTip database, 30 days of events | under 0.5 GB expected; it plateaus because old events are deleted daily |
| Latest backup (local copy, one) | a few MB |
| CI: one job at a time (toolchains, `target/`, Playwright browser) | up to 3 GB while it runs, gone after |
| Cached images (Testcontainers' PostgreSQL etc.) and build cache | capped at 2 GB by the nightly clean-up |
| **Expected at rest / peak** | **about 3.5 GB / about 7 GB**, leaving 5 GB under the limit |

## Inside the box

```
CT 117 platform (Alpine, OpenRC)
├─ dockerd  (log driver: syslog; builder GC keeps 2 GB)
│   ├─ glitchtip-web, glitchtip-postgres, glitchtip-valkey   label homelab.part=glitchtip
│   └─ runner-<owner>__<repo>  (one per repo, --rm, ephemeral) label homelab.part=ci
├─ platform-panel   :8080   (Go, OpenRC service, runs as root*)
├─ crond: backup 02:30, clean-up 03:30, event prune (GlitchTip's own)
└─ /mnt/omv  (NFS from OMV via the host)
```

\* The panel needs the Docker socket and `/etc`; Docker access is root
anyway. Kept small instead: no shell endpoint, every action is a fixed
function (see Security).

### Runner

Same as on `main`: one ephemeral container per job, per repo, from the
`homelab-runner` image; the GitHub token stays on the Proxmox host and the host
timer pushes 1-hour registration tokens in. Changes:

- OpenRC service `gh-runner.<owner>__<repo>` under `supervise-daemon`
  instead of a systemd template.
- Each job container: `--memory 2g --cpus 3` (panel settings), label
  `homelab.part=ci`.
- The repo list moves from `services/runner/repos.txt` to the panel's
  settings. The host timer reads it from `GET /api/v1/runner/repos` with a
  **read-only key** [AUTH-06].
- Only the owner's repos are registered. A public repo must have "Require
  approval for all outside collaborators" on, so a fork's pull request can't
  run on this box.

### Disk guard [anti-goal 1]

Part of the panel. Every 30 s it reads free space on `/`:

- under **2.5 GB** (setting): stop accepting new jobs (stop the runner
  services), run the CI clean-up;
- under **1.5 GB** (setting): also kill running containers labelled
  `homelab.part=ci`;
- never touches `homelab.part=glitchtip`;
- logs it, counts it (`platform_disk_guard_trips_total`), and alerts;
- starts the runners again once free space is back above the upper floor
  for 5 minutes.

The nightly clean-up (03:30): remove CI-labelled containers, images unused
for 3 days, build cache over 2 GB. GlitchTip's images are pinned and left
alone.

### GlitchTip

As on `main` (GlitchTip 7, PostgreSQL 17, Valkey, compose by digest), plus:

- events kept **30 days** (`GLITCHTIP_MAX_EVENT_LIFE_DAYS`, panel setting)
  [DATA-03];
- uploads (source maps, attachments) in `/mnt/omv/glitchtip/uploads`; if OMV
  is down, uploads fail and events still arrive;
- new issues to the phone through GlitchTip's webhook alert into ntfy, as
  written on `main` (`docs/GLITCHTIP.md`, HOME-20);
- port 8000 on the LAN only, behind the CT firewall [SEC-10].

### Backups [REL-05, SEC-02, SEC-07, PKG-04]

Nightly 02:30:

1. `pg_dump -Fc` of GlitchTip's database, plus `/etc/glitchtip/env` and the
   panel's database, into one archive.
2. Encrypted with `age` to a **public key** in the panel settings. The private
   key is only in the owner's password manager, so the box can't read its own
   backups.
3. Written to `/mnt/omv/backups/` with a temp name, then renamed. The newest
   **14** are kept there (setting). The newest dump is also kept **locally,
   unencrypted** (the box holds the live database anyway) for the restore
   test and a fast restore.
4. `platform_backup_last_success_timestamp_seconds` pushed to both
   VictoriaMetrics.

If OMV is down: the backup keeps the local copy, reports failure, and the
alert fires after 2 days. OMV (VM 101) runs on eiyan2, but its data disks
are **separate physical drives** (owner, 2026-12-09): the copy survives a full
or broken thin pool and a broken CT. If eiyan2 itself dies the drives are
intact but unreachable until OMV runs again. Protection against the box deleting its
own backups (ransomware, a bad prune): OMV's own snapshots of the share, set
up by the owner in OMV; the design doesn't depend on them.

Restore test (`restore-test.sh`, panel action): decrypt needs the private key,
so the scheduled test restores the **local unencrypted dump** into a scratch
database and compares tables; a full restore from OMV is rehearsed by hand
with the key (OPS-06).

## The control panel

### Pages [FUNC-02, FUNC-04]

Phone and desktop browsers, same look as Command Center.

| Page | Shows | Changes |
|---|---|---|
| **Status** | disk free/used per part, memory, each part up/down, runner idle/busy/paused, last backup and result, guard state | - |
| **Storage** | the OMV mount: present, writable, free space | the folders under `/mnt/omv` for backups and uploads; "test write" |
| **Backups** | last 14 on OMV with size and date, local copy | time, how many kept, the `age` public key; "back up now", "test restore" |
| **GlitchTip** | version, event count, database size | days events are kept |
| **Runner** | repos, registered/online, last jobs | repo list, job memory/CPU, guard floors, clean-up time; "pause"/"resume", "clean up now" |
| **Actions** | - | restart GlitchTip / runners / panel |
| **Keys** | API keys, scope, last used | create, revoke, turn Command Center's key off |
| **Audit** | who did what, when, from where | - |

Updating versions is **not** a panel action: versions are pinned in git and
deployed from the host (`scripts/ansible.sh platform --yes`, with a snapshot
first). The Status page shows the running versions.

### Login and access [AUTH-04, AUTH-05, SEC-11, SEC-13]

- **One middleware** wraps the router. Public: `/healthz`, `/readyz`,
  `/metrics`, `/login`, static assets. Everything else needs a session or an
  API key; an unknown route answers 401.
- Owner login: password + TOTP, from Command Center's `internal/auth`
  (throttle included). Session cookie, `HttpOnly`, `SameSite=Strict`, CSRF
  token on every form.
- **Action levels:**

| Level | Actions | Who |
|---|---|---|
| read | every GET | session, any key with `read` |
| operate | back up now, test restore, clean up now, pause/resume runner, restart a part | session; a key granted that action by name |
| change | any setting, the OMV folders, the repo list | session with **step-up** (TOTP in the last 5 min) |
| keys | create/revoke keys | session with step-up; never a key |

- **Command Center's key**: `read` + `backup_now`, `restore_test`,
  `cleanup_now`, `runner_pause`, `runner_resume`. Nothing at `change` or
  `keys`. One switch on the Keys page turns it off.
- **Host timer key**: `read` on `/api/v1/runner/repos` only.
- Every action is audited as its caller (`owner`, `key:command-center`,
  `key:host-timer`).
- **Fails closed**: an error in the access check denies. A half-applied
  setting is rolled back (write to a temp file, validate, rename; restart; if
  the restart fails, restore the old file and restart again). Errors to the
  client are plain messages; details go to the log. Text read from jobs or
  GlitchTip is shown escaped, never acted on.

### API [INTF-02, FUNC-01]

JSON over HTTP, `/api/v1/`, UTF-8. Errors:
`{"error": {"code": "...", "message": "..."}}` with 400/401/403/404/409/500.
Keys in `Authorization: Bearer <key>`; stored hashed.

| Method | Path | Level |
|---|---|---|
| GET | `/api/v1/status` | read |
| GET | `/api/v1/settings` | read |
| PUT | `/api/v1/settings` | change |
| GET | `/api/v1/runner/repos` | read |
| POST | `/api/v1/actions/{backup_now, restore_test, cleanup_now, runner_pause, runner_resume, restart}` | operate |
| GET | `/api/v1/backups` | read |
| GET | `/api/v1/audit` | read |

Validation [DATA-04]: folders must be under `/mnt/omv` and must not contain
`..`; repo names `owner/name`; numbers in a stated range (events 1-90 days,
backups kept 1-60, job memory 512 MiB to 2.5 GiB, floors 0.5 to 5 GB, lower
floor below upper); times `HH:MM`; the age key must parse.

### Storage of its own data [DATA-01]

SQLite (`modernc.org/sqlite`, as Command Center) at `/var/lib/platform/panel.db`:
`settings` (one row per key, with the previous value and who changed it),
`api_keys` (name, hash, actions, enabled, last used), `audit`, `owner`
(password hash, TOTP secret). Audit kept 180 days.

**Ansible vs the panel**: Ansible installs the binary and the service and
seeds defaults **only when the database doesn't exist**. After that the
panel owns the settings, so a playbook run never undoes them [anti-goal 2].

## Monitoring [OBS-01..06, REL-01, REL-03, REL-08]

- `/healthz`: the process is alive.
- `/readyz`: 200 when Docker answers and GlitchTip's web answers; 503
  otherwise. OMV missing = 200 with `"degraded"` (like Command Center's
  monitoring check), so a NAS restart doesn't fail the box.
- `/metrics`: `platform_build_info`, HTTP requests and duration by route,
  `platform_disk_free_bytes`, `platform_part_up{part}`,
  `platform_runner_state`, `platform_ci_jobs_total{result}`,
  `platform_backup_last_success_timestamp_seconds`,
  `platform_disk_guard_trips_total`, plus GlitchTip's own `/metrics`.
- Registered on both mon LXCs (`register-service.sh`, services `platform`
  and `glitchtip`).
- Logs: Docker → syslog → the node's collector (port 29514); the panel logs
  JSON with a level.

**Alert rules** (homelab-monitoring, `rules.yml`; each summary names the action):

| Alert | When | Action |
|---|---|---|
| platform is not responding | `up{service="platform"}` 0 for 5 min | open the panel or `pct status 117`; restart from Command Center |
| GlitchTip is down | `platform_part_up{part="glitchtip"}` 0 for 10 min | panel → Actions → restart GlitchTip; check the disk |
| platform backup has not run | backup timestamp older than 2 days | panel → Storage: is OMV mounted? Back up now |
| CI disk guard tripped | trips increase | panel → Runner: clean up; look at which job filled it |
| runner offline | runner state paused/down for 1 h outside a guard trip | panel → Runner: resume; check the GitHub token timer on the host |

Plus the existing PVE guest rules (stopped, disk full within 4 days).

**Targets**:
- Availability: best effort. CI may be down overnight, and apps keep errors
  while GlitchTip is down only as far as their SDK buffers.
- SLO: `/readyz` 99 % over 30 days, with a Grafana panel showing the share
  and the budget left.
- RPO 1 day, RTO 1 hour (rebuild the CT from the repo, restore the last dump).
- Panel pages under 1 s at p95; the Samples run under 15 min on this box.

**Success measure**: the share of CI runs that ran here rather than on
GitHub's runners, and a new GlitchTip issue reaching the phone within 5
minutes.

## Security summary [SEC-01..13, AUTH-07, DATA-02]

- LAN only; nothing inbound from the internet. The runner dials out.
- CT firewall (Proxmox, through OpenTofu): in, 8000 and 8080 from
  `192.168.0.0/24` (which includes the mon LXCs at .200/.201); everything
  else dropped.
- **Accepted risk**: jobs get the Docker socket, so any job is root on the
  box and can reach GlitchTip's containers and data. That's why only the
  owner's repos register and fork PRs need approval. The second-engine option
  would have removed this; the owner chose the simpler setup.
- Sensitive data: GlitchTip events can hold request data and user details from
  the apps' errors. Apps keep `send_default_pii` off; backups are encrypted;
  the database isn't published.
- Accounts on the box, listed in `docs/ENDPOINTS.md`: root (no SSH; Ansible
  goes through `pct exec`), `runner` uid 1001 in the job image, GlitchTip's
  superuser, the panel owner, the API keys.
- Secrets: `secrets.env.example` with key names only; `.env` added to
  `.gitignore`.
- Updates: a monthly run of the base and platform playbooks; critical and
  high fixes within 14 days. Each run takes a `pct snapshot` first and rolls
  back by `pct rollback` [OPS-05].

## Rehearsals before calling it live [OPS-06, OPS-07]

Recorded in `docs/PLATFORM.md` with dates, as part of the HOME-5 release gate:

1. **Reboot**: reboot eiyan2; the box comes back, the runner takes a job,
   GlitchTip takes an event.
2. **Update and rollback**: a playbook run with a snapshot, then `pct rollback`.
3. **Restore**: a fresh CT from OpenTofu, the newest OMV backup decrypted with
   the owner's key, GlitchTip back with its issues.
4. **Disk full**: a sample job that writes until the guard trips; GlitchTip
   keeps taking events.
5. **OMV down**: stop the share; the backup fails and alerts, nothing else
   breaks.

## Tests [SCOPE-03, SCOPE-07]

Go tests for the panel:
- an unknown route answers 401;
- Command Center's key gets 403 on a `change` action and on a key action;
- a disabled key gets 401;
- the access check denies when it errors;
- every validation rule, a bad value refused;
- a failed restart rolls back the setting;
- the guard's floors are driven by a fake disk reader.

Plus the Ansible role through ansible-lint, and the sample jobs on the box.

## What changes in the repo

- `tofu/guests.tf`: CT 117 becomes `platform` (Alpine, 4 cores, 3 GiB, 12
  GB); CT 118 removed; firewall rules; `lifecycle.ignore_changes` on mount
  points.
- `scripts/setup-host.sh` / a new `scripts/platform-mount.sh`: check the OMV
  storage exists, create `platform/` on it, `pct set 117 -mp0 ...`.
- `ansible/roles/platform` replaces `github_runner` and `glitchtip`: Alpine
  packages, OpenRC services, crond, Docker daemon settings, the panel binary.
- `services/panel/`: the Go source, tested in CI. *Builder's call, marked:*
  the repo is private, so the host can't fetch a release asset without a
  token; the playbook builds the binary **on the box** in a throwaway
  `golang` container from the pinned source, then removes the image (about
  0.6 GB for a few minutes, inside the 5 GB headroom).
- homelab-monitoring: an SLO panel (the 30-day `/readyz` share and the
  budget left) on the services dashboard.
- `scripts/runner-token.sh`: reads the repo list from the panel.
- `docs/PLATFORM.md` replaces `RUNNER.md` and `GLITCHTIP.md`; ENDPOINTS,
  README and the open-items list updated.
- homelab-monitoring: the five alert rules (its own repo).

## What the owner does by hand

1. On OMV: an NFS share (e.g. `homelab`), exported to eiyan and eiyan2.
2. In Proxmox: Datacenter → Storage → Add → NFS, ID `omv-homelab`.
3. Make an `age` key pair; the private half goes in the password manager, the
   public half into the panel.
4. The host steps already in `docs/SETUP.md`, then the platform ones.
5. First panel login: make the owner account with
   `pct exec 117 -- platform-panel adduser` (prints the TOTP setup key, like
   Command Center), then create the host-timer key in the panel and store it
   on the host as `PLATFORM_READ_KEY` in `/etc/homelab/secrets.env`. Until
   that key exists, `runner-token.sh` says so and registers nothing.

## Calls made in this design (owner to check)

- Defaults: events 30 days, 14 backups on OMV, guard floors 2.5 / 1.5 GB,
  job caps 2 GiB / 3 cores, clean-up of images unused 3 days, audit 180 days.
- Command Center's key gets read + the five operate actions, no settings.
- Versions are updated from the host, not from the panel.
- Backups encrypted with `age`; the box can't read its own OMV copies.

## Left to the builder

- The exact Alpine version (latest stable, at least two weeks old) and the
  package names.
- How the NFS share's owner maps to the unprivileged CT (squash to a uid the
  CT can write as, or chown on the host); write it in the runbook.
- Whether `keyctl` is needed with the chosen Docker version.
- The panel's page layout within the Command Center look.
- Whether the OpenTofu token's role needs a privilege added for firewall
  rules (`pve-privs.py`).
