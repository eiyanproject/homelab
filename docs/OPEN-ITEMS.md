# Open items

What waits on the owner, in one list. Plane HOME (state **Needs you**) has
the same items per ticket; tick them off here and there together.

## To deploy the platform box (docs/PLATFORM.md)

- [ ] Make CT 117 privileged: `create-lxc.sh --recreate --yes` on eiyan2
      (destroys the unprivileged one; the panel login is set up again).
- [ ] The OMV share in Panel → Settings → Storage (`\\192.168.0.100\<share>`,
      an OMV user with write access), Test, Save, Mount. The Proxmox CIFS
      storage added earlier is no longer used by the box; remove it if
      nothing else uses it.
- [ ] `age-keygen`: private key into the password manager, public key kept
      for the panel.
- [x] GitHub fine-grained token (Administration: read and write on the
      runner's repos); `create-lxc.sh` asks for it.
- [x] Repo public; `create-lxc.sh` by curl made the checkout and deploy key.
- [x] On the host: `create-lxc.sh --yes` (CT, install, panel login with its
      TOTP key, the host-timer key, the token timer) - 2026-12-10.
- [ ] Panel -> Settings: the `age1...` public key, the repo list.
- [ ] GlitchTip superuser (`manage.py createsuperuser`), organization,
      projects, DSNs into each app's `.env`.
- [ ] Register `platform` (`:8080`) and `glitchtip` (`:8000`) on both mon
      LXCs (`register-service.sh`).
- [ ] GlitchTip -> Alerts -> webhook to ntfy; a test error reaches the phone.
- [ ] Repository variable `RUNS_ON` = `["self-hosted","homelab"]`, then
      start **Samples** by hand on the box (docs/CI.md, "still to prove").
- [ ] The five rehearsals in docs/PLATFORM.md, with dates.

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
