# Outline wiki and the vault sync (HOME-21 to 23)

Status: approved by the owner, 2026-12-11 (build up to the install and update scripts; Cloudflare later).
Changed 2026-12-24: edits in Outline can be saved to the vaults
(`2026-12-24-wiki-write-back-design.md`).

## Why

Every note lives in an Obsidian vault on the owner's devices, synced through
the Syncthing hub (CT 107). The owner wants to **read all of it from a
browser anywhere**, outside the LAN, without carrying Obsidian. Decided in
MON-20 (2026-12-07, vault `Tool review/Wiki.md`): Outline, everything from the
vaults in it, reached only through a public hostname behind Cloudflare Access,
with Access as Outline's login. The vaults stay the source of truth; the sync
is one way.

## Goals

- Every vault CT 107 holds appears in Outline, one **collection per vault**,
  the vault's folders as nested pages, kept current within about a minute of
  a note arriving on CT 107.
- Links between notes, and pictures/attachments, work in Outline.
- One login: Cloudflare Access. Reached at `https://wiki.eiyanproject.com`
  (name proposed by Claude; the owner may pick another).
- Built like the other homelab systems: OpenTofu + Ansible from this repo,
  `create-lxc.sh`/`update-lxc.sh` on the node, `/metrics` and `/readyz`
  registered on both mon LXCs, logs to rsyslog, ENDPOINTS.md entries, a dev
  copy in Docker on the PC and a dev command API from day one.

## Non-goals

- Edits in Outline flowing back to the vaults. Outline is a read view.
- A login on the LAN. The LAN port exists only for Caddy (via Tailscale) and
  the sync; Outline's only sign-in is Access OIDC, which works only at the
  public hostname.
- Backups of Outline. **The vaults are the backup** (owner, 2026-12-11): a
  lost CT is rebuilt and resynced. Lost on a rebuild: stars, comments, the
  Outline API key and sign-in (redone through Access).
- Search beyond Outline's own, other users, sharing.

## Anti-goals

- A wiki fault touching the vaults or CT 107. The sync only **receives** from
  CT 107 and never writes into a vault folder.
- Pages piling up as duplicates, or links breaking on every sync.
- A sync that silently stops. `/readyz` and an alert must say so.

## Constraints

- Node **eiyan** (owner, 2026-12-11): 7.4 GiB RAM, 4.25 GiB free and 59 GB
  disk free on 2026-12-11 (VictoriaMetrics). The CT takes about 1.5 GiB.
- Homelab rules (CLAUDE.md): latest versions, no pins (Postgres stays
  `17-alpine`); no secret in git; nothing opens a port to the internet;
  every address/key in `docs/ENDPOINTS.md`; no Proxmox HA; OpenTofu never
  replaces a running guest.
- Public hostnames go Access -> Cloudflare Tunnel -> OCI Caddy -> Tailscale ->
  LAN (vault-loop `docs/N8N.md`), with Access over the whole hostname and no
  bypass. OCI runs only Caddy + ntfy: nothing of the wiki goes there except a
  Caddy site block.
- The vaults are about 1,000 notes, 7 MB, in 16 vaults (2026-12-11).

## Approaches

**Where it runs** (owner picked): its own CT on eiyan. Considered: its own CT
on eiyan2 (more free RAM, but the owner wants it on eiyan), or inside the
platform box CT 117 (no new CT, but 5.9 GB free on 12 GB and a CI build that
fills the disk would take the wiki down).

**How notes get in** (owner picked A):
- **A. The wiki CT runs its own Syncthing** and receives every vault from
  CT 107 read-only; a sync program on the same CT watches the files and
  writes to Outline's API on localhost. Self-contained; Outline keeps the
  last copy if CT 107 is down. About 50 MB more RAM.
- B. A sync program on CT 107 posting to Outline over the LAN: no second copy,
  but a wiki fault would sit in vault-loop's sync box, and it is a second
  system to update.
- Dropped: re-importing a zip with Outline's importer, which makes new pages
  each time, so links and bookmarks break and pages duplicate.

**Backups** (owner picked): none; rebuild from the vaults. Considered: a
nightly encrypted dump to OMV like CT 117, which needs a privileged CT and a
storage settings page.

## The design

### The CT

- CT **118** `wiki` on eiyan, `192.168.0.118` (the lab's address rule;
  `scripts/tofu.sh` refuses if taken), Alpine, **unprivileged** with
  `nesting` + `keyctl` for Docker. Made with `pct create` by
  `scripts/create-wiki.sh` and listed in `tofu/host-guests.tf` (changed
  2026-12-12: the first apply on eiyan was refused, as only root@pam may set
  `keyctl`). 2 cores, 1536 MB RAM, 512 MB swap, **6 GB disk**
  (owner, 2026-12-11; RAM is Claude's sizing).
- Ansible role `wiki` (after `base`): Docker, then one compose project in
  `/opt/wiki`:
  - `outline` - `outlinewiki/outline:latest`, port 3000 on the LAN,
    `FILE_STORAGE=local` in a volume, `URL=https://wiki.eiyanproject.com`,
    `FORCE_HTTPS=false` behind Caddy, OIDC settings below.
  - `postgres` - `postgres:17-alpine`, volume.
  - `valkey` - `valkey/valkey:alpine` (Outline's Redis).
  - `syncthing` - `syncthing/syncthing:latest`, data in `/srv/vaults`,
    GUI on LAN `:8384`.
  - Docker log driver `syslog`, as on CT 117.
- Secrets generated on the CT on first install and never rewritten:
  `SECRET_KEY`, `UTILS_SECRET`, the Postgres password (`/opt/wiki/.env`,
  mode 600). The OIDC client secret and the Outline API key are given by the
  owner (below) and stored on the CT only.
- Host scripts: `create-lxc.sh` and `update-lxc.sh` gain a target,
  `platform` (default, today's behaviour) or `wiki`; same plan-until-`--yes`
  and resume-where-it-stopped rules. Update drains nothing; it snapshots,
  pulls latest images, recreates.

### Login (Cloudflare Access as OIDC)

Two Access applications, both made by the owner in the Cloudflare dashboard
(steps written in `docs/WIKI.md`):
1. **Self-hosted** app over the whole `wiki.eiyanproject.com`, the owner's
   policy, made before the DNS record exists.
2. **SaaS (OIDC)** app: redirect URL
   `https://wiki.eiyanproject.com/auth/oidc.callback`; gives client ID,
   secret and the auth/token/userinfo URLs, which go into Outline's
   `OIDC_*` settings (`OIDC_DISPLAY_NAME=Cloudflare`,
   `OIDC_USERNAME_CLAIM=email`, scopes `openid profile email`).

Plus a Caddy site block on OCI and a tunnel route, like n8n's. Check: without
an Access session `curl -sI https://wiki.eiyanproject.com/` answers `302` to
`<team>.cloudflareaccess.com`.

### Syncthing on the CT

- Changed 2026-12-12 (owner: "automatically, like my other stuff"):
  `scripts/wiki-pair.sh` on eiyan, every 15 minutes, pairs both sides and
  shares every CT 107 folder with the wiki box through CT 107's REST API
  (its key in eiyan's secrets.env). No introducer: the wiki box needs only
  the hub, not the hub's other devices. The original by-hand design:
- CT 107 is added as a device, **introducer + auto-accept folders**, so every
  vault it shares (and any new vault later) lands under `/srv/vaults/<vault>`
  as **receive-only** (Syncthing's default folder settings on the CT set
  type `receiveonly`, so auto-accepted folders get it too). The owner approves the new device on CT 107 and shares
  the vaults there once.
- The Syncthing API key stays in its own config on the CT; the sync reads it
  to learn when a folder is idle.

### The sync program (`services/wiki-sync`, Go)

One binary, run by OpenRC, LAN `:8090`:
- **Watches** `/srv/vaults` (fsnotify) and waits until the folder is idle
  (Syncthing API) plus a 10 s debounce; also a full pass every 15 min and a
  forced full reconcile nightly (rewrites every page from the vault, which
  undoes any edit made in Outline).
- **Mapping**: SQLite `/var/lib/wiki-sync/state.db`: vault path -> Outline
  document id, content hash. A note is matched by path; a rename is detected
  by same hash + removed path and becomes a move/rename of the same page, so
  its URL stays. Unchanged hash = no API call.
- **Layout**: top folder = collection (created if missing, description
  "Synced from the <vault> vault. Edits here are overwritten."). Each folder
  is a page; when the folder holds a note with the folder's own name
  (`Tool review/Tool review.md`, the vaults' habit) that note is the folder
  page, else the page lists its children. Skipped: `.obsidian`, `.trash`,
  `_tools`, `.stfolder`, Syncthing temp files, anything not `.md` that no
  note links to.
- **Markdown**: YAML frontmatter dropped; `%%comments%%` dropped;
  `[[Note]]`, `[[Note|alias]]`, `[[Note#Heading]]` become links to the Outline
  page (resolved like Obsidian: same vault, shortest unique path); unresolved
  ones become plain text. `![[image.png]]` and `![](x.png)` become uploads via
  Outline's attachments API; other linked files are uploaded as attachments.
  Two passes per run: create missing pages, then write bodies, so links to new
  pages resolve.
- **Deletes**: a note gone from the vault -> its page deleted; a vault no
  longer shared -> its collection deleted.
- **Lost state**: if `state.db` is missing, the sync deletes the collections it
  made (by their description marker) and builds them again.
- **API key**: an Outline API key the owner makes after the first sign-in
  (Settings -> API), saved with `wiki-sync setkey` (hidden prompt) to
  `/etc/wiki-sync/api-key`, mode 600. Until it exists `/readyz` says so and the
  sync waits.
- **HTTP**: `/readyz` (Outline reachable, key present, Syncthing reachable,
  last pass ok and under 1 h old), `/metrics` (`wiki_sync_*`: notes, pages
  written, errors, last success time, `_build_info`), `/status` (one LAN page:
  last pass, per-vault counts, last errors).
- **Dev exec** (like CT 117's panel): `POST /api/v1/dev/exec`, only with
  `serve --dev-exec` (Ansible `wiki_dev_exec: true` until the security phase),
  key from `wiki-sync addkey --actions dev_exec`, audited. Key on the PC in
  `homelab/.dev-wiki-key` (git-ignored).

### Monitoring

- Register `wiki-sync :8090` (metrics) and Outline `:3000/_health` on both mon
  LXCs (`register-service.sh`).
- Alert rules in homelab-monitoring: wiki-sync `/readyz` down 10 min; last
  successful pass older than 1 h.

### Dev copy (`dev/`)

The dev box gets a `wiki` target: an Alpine/OpenRC container installed by the
real role, a **mock OIDC provider** container standing in for Access (dev
only), and a fixture vault plus a read-only copy of real vaults as the
"received" folders (no Syncthing peer in dev). Tests there: first full sync,
a rename keeps the URL, a delete, a link to a new note, an image, lost
state rebuild, a re-run of the role changes nothing.

### Docs

`docs/WIKI.md` (runbook: owner steps for Cloudflare, Caddy, Syncthing
approval, API key; update; rebuild), `docs/ENDPOINTS.md` rows (CT 118
addresses, OIDC client secret, Outline API key, Syncthing API key, dev key),
`docs/OPEN-ITEMS.md`, README table row, vault build note.

## Owner steps (written out in docs/WIKI.md)

1. Cloudflare: the two Access apps, the tunnel route; the OCI Caddy block
   (the same Caddy -> Tailscale -> LAN path n8n uses).
2. `create-lxc.sh wiki --yes` on eiyan; paste the OIDC client ID/secret when
   it asks (hidden prompt).
3. CT 107: accept the new device, share the vaults (now automatic,
   `scripts/wiki-pair.sh`).
4. Sign in once at the public URL, make an API key, `wiki-sync setkey`.

## Left to the builder

- How the scripts take a target, and the role's task layout.
- Outline's exact environment names and whether it migrates on start (check
  the current docs).
- The mock OIDC image for dev.
- Go libraries (follow the panel's: stdlib HTTP, SQLite driver it uses).

## Calls Claude made (check these)

- Hostname `wiki.eiyanproject.com`; CT 118; 1.5 GiB RAM (disk 6 GB is the owner's).
- Frontmatter dropped rather than shown.
- Nightly forced reconcile overwrites Outline edits.
- Folder page = the note named like the folder.
- No control panel (nothing to set); `/status` page only.
