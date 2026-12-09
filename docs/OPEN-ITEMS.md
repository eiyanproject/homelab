# Open items

What waits on the owner, in one list. Plane HOME (state **Needs you**) has
the same items per ticket; tick them off here and there together.

## To deploy the platform box (docs/PLATFORM.md)

- [ ] OMV: NFS share exported to eiyan and eiyan2
      (`rw,all_squash,anonuid=100000,anongid=100000`).
- [ ] Proxmox: Datacenter -> Storage -> Add -> NFS, ID `omv-homelab`.
- [ ] `age-keygen`: private key into the password manager, public key kept
      for the panel.
- [ ] GitHub fine-grained token (Administration: read and write on the
      runner's repos) saved as `GH_RUNNER_PAT` on the host.
- [ ] On the host: `setup-host.sh --yes`, `tofu.sh --yes`,
      `platform-mount.sh --yes`, `ansible.sh platform --yes`.
- [ ] `pct exec 117 -- platform-panel adduser`; TOTP key into the
      authenticator.
- [ ] `platform-panel addkey --name host-timer --actions runner_repos`; token
      saved as `PLATFORM_READ_KEY`; `runner-token.sh --install-timer --yes`.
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
