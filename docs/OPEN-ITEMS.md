# Open items

What waits on the owner, in one list. Plane HOME (state **Needs you**) has
the same items per ticket; tick them off here and there together.

## Platform box (docs/PLATFORM.md)

Still to do:

- [ ] Panel -> Settings -> Storage: backup folder `server/backups`, Save
      (the last change did not save; backups still go to `/mnt/omv/backups`).
- [ ] Remove the Proxmox CIFS storage added earlier, if nothing else uses
      it (the box mounts the share itself).
- [ ] GlitchTip DSNs into the apps' `.env`: the `web-video-editor` and
      `catalog` projects exist and both apps report server and browser errors
      once `SENTRY_DSN` is set (2026-12-13). Still to do: copy each DSN
      (GlitchTip → project → Settings → Client Keys) into
      `/opt/web-video-editor/.env` and catalog-api's `deploy/.env`, then
      re-run each app's installer.
- [ ] GlitchTip -> Alerts -> webhook to ntfy; a test error reaches the phone.
- [ ] The five rehearsals in docs/PLATFORM.md, with dates.

Done:

- [x] GitHub fine-grained token (Administration: read and write on the
      runner's repos); `create-lxc.sh` asks for it.
- [x] Repo public; `create-lxc.sh` by curl made the checkout and deploy key.
- [x] On the host: `create-lxc.sh --yes` (CT, install, panel login with its
      TOTP key, the host-timer key, the token timer) - 2026-12-10.
- [x] CT 117 privileged (`create-lxc.sh --recreate --yes`).
- [x] The OMV share in Panel -> Settings -> Storage, mounted.
- [x] `age-keygen`: private key in the password manager, public key in the
      panel; a backup decrypted and restore-tested.
- [x] Panel -> Settings: the repo list; the runner is online on GitHub.
- [x] GlitchTip superuser and organization.
- [x] `platform` (`:8080`) and `glitchtip` (`:8000`) registered on both mon
      LXCs.
- [x] Repository variable `RUNS_ON`; **Samples** passed on the box
      (go, rust, typescript, python) - 2026-12-11.
- [x] Update drain proved on the box - 2026-12-11.

## Wiki box (docs/WIKI.md)

- [x] On eiyan: `create-lxc.sh wiki --yes` (CT 118 up, 2026-12-11).
- [ ] On eiyan: `create-lxc.sh wiki --yes` again for step 4 (pairs Syncthing
      with CT 107, shares the vaults, 15-minute timer; asks for CT 107's API key).
- [ ] Syncthing on CT 118: GUI password.
- [ ] Register wiki-sync (`192.168.0.118:8090`) on both mon LXCs.
- [ ] Later (HOME-22): Cloudflare Access apps, tunnel route, OCI Caddy block,
      `/etc/wiki/oidc.env`, first sign-in, `wiki-sync setkey`.

## Optional

- [ ] OMV's own snapshots of the share, so the box can't delete its only
      backups.
- [ ] "Require approval for all outside collaborators" on any public repo
      that registers with the runner.

## Built later (increments after the first deploy)

- Panel pages: Storage, Backups, GlitchTip, Runner, Keys, Audit (the API
  already serves backups and audit; keys come from `platform-panel addkey`
  until the Keys page).
- Command Center's side: its key and the platform card.
- Security phase: `platform_dev_exec: false`, delete the `claude-dev` key;
  `wiki_dev_exec: false`, delete the wiki dev key.
- Alert rules for the wiki in homelab-monitoring (wiki-sync `/readyz` down,
  no successful pass for 1 h).
- After-update checks (owner's pick, parked 2026-12-13): a read-only
  `scripts/smoke.sh` in each app repo (health, running version, main
  page, one real action); `update-lxc.sh` runs it at the end, snapshots
  by default, and on failure names the failed check and prints the
  rollback command (no automatic rollback); CI runs it against the
  Docker dev copy; the update playbook reuses it. Systems: command-center,
  homelab, homelab-monitoring, learnbox, recipe-catalog, vault-loop,
  vnc-gateway, catalog-api/ui, web-video-editor, kakeibo.
