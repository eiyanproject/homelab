# The wiki box (CT 118)

Every Obsidian vault, readable in a browser: Outline, fed from the vaults
(HOME-21 to 23, design `docs/superpowers/specs/2026-12-11-outline-wiki-design.md`).
Text edits made in Outline are saved back to the vaults where that is
switched on ([Save edits](#save-edits-made-in-outline)).

```
hub CT 107 (Syncthing) <--vaults (back only with "save edits" on)--> CT 118 /srv/vaults
                                                  | wiki-sync (:8090)
                                                  v
                                   Outline (:3000) <- Postgres, Valkey
                                                  ^
        you -> Cloudflare Access -> tunnel -> OCI Caddy -> Tailscale (later)
```

- **CT 118 `wiki`** on eiyan, `192.168.0.118`, Alpine, unprivileged with
  nesting + keyctl, 2 cores, 1.5 GiB, **6 GB disk**. Made with `pct create`
  by `scripts/create-wiki.sh` (only root@pam may set keyctl, an OpenTofu token
  can't) and listed in `tofu/host-guests.tf`; installed by Ansible
  (`ansible/roles/wiki`).
- Docker (`/opt/wiki/compose.yaml`, OpenRC service `wiki`): Outline
  (`outlinewiki/outline:latest`), `postgres:17-alpine`, `valkey/valkey:alpine`,
  `syncthing/syncthing:latest` (host network). Data in `/srv/wiki`.
- **wiki-sync** (`services/wiki-sync`, Go, OpenRC service `wiki-sync`) on
  `:8090`: one Outline collection per vault, folders as nested pages, a
  folder's page is its folder note (`X/X.md`). Notes are kept by path, so a
  renamed note keeps its page and URL. Obsidian links, embeds and pictures
  become Outline links and uploads; frontmatter and `%% comments %%` are
  dropped; code is left alone. Edits made in Outline are overwritten, unless
  "save edits" is on for the vault.
- **When it syncs**: it looks at the files every 30 s and syncs once they hold
  still (and Syncthing has no file half-written); a full pass every 15 min;
  every page rewritten nightly around 03:00. **Sync now** and **Rewrite every
  page** on the status page (`http://192.168.0.118:8090/`).
- **No backups: the vaults are the backup.** A lost box is made again and
  resynced; lost are only stars, comments, the sign-in and the API key (and
  an Outline edit still held, below).

## Save edits made in Outline

Off until switched on, per vault or for all of them (new ones too), on the
status page `http://192.168.0.118:8090/` under **Vaults**. Design:
`docs/superpowers/specs/2026-12-24-wiki-write-back-design.md`.

- **On**, wiki-sync makes the vault's Syncthing folder on this box
  send-and-receive (receive-only again when switched off). It refuses while
  the folder is still syncing or has local changes (Syncthing's **Revert Local
  Changes** clears those) and leaves the vault's pages alone until it can.
- An edit is saved once the page has been left alone for a minute. Only the
  edited passages of the note change; properties, `%% comments %%`, `[[links]]`
  and list markers stay.
- **Changed on both sides:** different parts are merged. For the same part (or
  lines next to each other) the vault's version stays and Outline's is saved
  as a note in **`Outline conflicts/`** at the vault's top. Not beside the
  note: vault-loop makes a ticket of every note appearing in its folders.
- **Held edits**: what cannot be placed safely is listed on the status page
  with the reason, and that page is left alone: vault changes do not reach
  it either. Edit the page again, or press **Discard the edit**. Held are:
  pictures or files added in Outline, text on a folder page with no note, a
  note deleted in the vault meanwhile, and edits that would not come back the
  same.
- **Not saved**: new, renamed, moved or deleted pages.
- The note from before each write is kept 30 days in
  `/var/lib/wiki-sync/backup/<vault>/`; Outline's own page history has the rest.
- Editing a vault-loop ticket note in Outline runs triage, as in Obsidian.

## Install

On **eiyan**, as root (`create-lxc.sh wiki` hands over to `scripts/create-wiki.sh`):

```bash
/home/scripts/homelab/scripts/create-lxc.sh wiki          # plan, changes nothing
/home/scripts/homelab/scripts/create-lxc.sh wiki --yes
```

It makes the CT with `pct create`, sets its firewall, installs it with Ansible
(a snapshot first), waits for wiki-sync, then pairs Syncthing with the hub
(below). Run it again after a failure: done steps are skipped. The first time
it asks for **CT 107's Syncthing API key** (CT 107's GUI
`http://192.168.0.36:8384` -> Actions -> Settings -> General -> API Key); it
is kept in `/etc/homelab/secrets.env` on eiyan as `HUB_SYNCTHING_API_KEY`.

**The vaults from the hub, automatically:** `scripts/wiki-pair.sh` adds each
Syncthing to the other (the hub as `hub`, auto-accept; the wiki box as
`wiki` on the hub) and shares **every folder CT 107 holds** with the wiki
box. They arrive in `/srv/vaults/<folder>`, receive-only unless "save edits" is on, and wiki-sync puts
them in Outline. The timer `homelab-wiki-pair.timer` on eiyan runs it every
15 minutes, so a vault added to CT 107 is in the wiki within about 15 minutes
plus a sync. It only adds - it never unshares a folder or removes a device.
`systemctl list-timers homelab-wiki-pair.timer`; `journalctl -u
homelab-wiki-pair` shows what it shared; `scripts/wiki-pair.sh` alone prints
what it would do.

Then by hand:

1. **Syncthing** at `http://192.168.0.118:8384`: set a GUI user and password
   (Actions -> Settings -> GUI).
2. Register wiki-sync with monitoring on **both** mon LXCs (homelab-monitoring
   `scripts/register-service.sh`, target `192.168.0.118:8090`).
3. Claude's dev key, while developing: `pct exec 118 -- /usr/local/bin/wiki-sync devkey`
   into `homelab/.dev-wiki-key` on the PC (git-ignored).

Until the login below exists, Outline has no way to sign in, so there is no
API key yet: wiki-sync waits, and its `/readyz` says `outline_key: missing`.

## Later: the public hostname and the login (HOME-22)

Not done yet. In this order:

1. Cloudflare Zero Trust -> Access -> Applications:
   - a **self-hosted** app over all of `wiki.eiyanproject.com`, your policy,
     made **before** the DNS record;
   - a **SaaS** app, protocol **OIDC**, redirect URL
     `https://wiki.eiyanproject.com/auth/oidc.callback`, scopes
     `openid email profile`. Note its client ID, client secret and the
     authorization, token and userinfo endpoints.
2. The tunnel route and the OCI Caddy site block for `wiki.eiyanproject.com`
   -> `192.168.0.118:3000`, like n8n's (vault-loop `docs/N8N.md`).
3. On CT 118, `/etc/wiki/oidc.env` (mode 600), then `rc-service wiki restart`:

   ```
   OIDC_CLIENT_ID=...
   OIDC_CLIENT_SECRET=...
   OIDC_AUTH_URI=https://<team>.cloudflareaccess.com/cdn-cgi/access/sso/oidc/<client id>/authorization
   OIDC_TOKEN_URI=https://<team>.cloudflareaccess.com/cdn-cgi/access/sso/oidc/<client id>/token
   OIDC_USERINFO_URI=https://<team>.cloudflareaccess.com/cdn-cgi/access/sso/oidc/<client id>/userinfo
   OIDC_USERNAME_CLAIM=email
   OIDC_DISPLAY_NAME=Cloudflare
   OIDC_SCOPES=openid profile email
   ```

4. Sign in at `https://wiki.eiyanproject.com` (the first account is the
   admin). Settings -> API -> new key, then on the node:
   `pct exec 118 -- /usr/local/bin/wiki-sync setkey` and paste it. The first full sync of
   ~1,100 pages takes about 5 minutes.
5. Check: without an Access session
   `curl -sI https://wiki.eiyanproject.com/` answers `302` to
   `<team>.cloudflareaccess.com`, never `200`.

## Update and roll back

```bash
/home/scripts/homelab/scripts/update-lxc.sh wiki          # what is new, what the role would change
/home/scripts/homelab/scripts/update-lxc.sh wiki --yes
```

It pulls the checkout, snapshots CT 118 (`pre-ansible-<time>`, newest 3
kept), runs the role and waits for wiki-sync. The role pulls the newest
images and rebuilds wiki-sync only when its code changed. **Disk:** Outline's
image is ~1.5 GB; with less than 2.5 GB free the old image is removed before
the pull (Outline is down for the pull), and superseded images are pruned
after. To go back: the `pct rollback 118 pre-ansible-...` line it printed.

## When something is wrong

- `http://192.168.0.118:8090/` (status page) and `/readyz`: Outline, the API
  key, Syncthing and the last pass, each `ok` or the reason. The metric
  `wiki_sync_held_pages` counts held edits.
- Logs: VictoriaLogs on mon-eiyan (`hostname:wiki`), tags `wiki-sync`,
  `wiki-outline-1`, `wiki-syncthing-1`; or `/var/log/messages` in the CT.
- A page deleted in Outline by hand comes back on the next pass; a whole
  collection too. `pct exec 118 -- /usr/local/bin/wiki-sync once --force`
  rewrites everything now (or **Rewrite every page** on the status page).
- Lost `/var/lib/wiki-sync/state.json`: the next pass deletes only the
  collections wiki-sync made (their description says so) and builds them
  again (links to pages change once).
- Known limit: a wiki link with `code` inside it
  (``[[Note#Part (`x`)]]``) stays as text.

## Security phase

`wiki_dev_exec: false` in `ansible/roles/wiki/defaults/main.yml`, run
`update-lxc.sh wiki --yes`, delete `/etc/wiki-sync/dev-key` and the PC's
`.dev-wiki-key`. The Syncthing GUI password is set by hand at install.
