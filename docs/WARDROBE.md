# The wardrobe box (CT 119)

The owner's wardrobe app: clothes from photos, and what to wear for the time,
occasion, season and style. Its code is in
[eiyanproject/wardrobe](https://github.com/eiyanproject/wardrobe); this repo
makes the container, installs it, updates it and goes back.

- **CT 119 `wardrobe`** on eiyan, `192.168.0.119`, Alpine, unprivileged with
  nesting + keyctl, 2 cores, 768 MB, **2 GB disk** (both measured: the vault's
  *Wardrobe/Sizing*). Made with `pct create` by `scripts/create-wardrobe.sh`
  (only root@pam may set keyctl) and listed in `tofu/host-guests.tf`;
  installed by Ansible (`ansible/roles/wardrobe`).
- Docker, OpenRC service `wardrobe`, two containers: `app` (`:8080`, pages and
  API) and `tagger` (no port; names clothes and reads labels). The app works
  without the tagger.
- **A version is a commit.** The wardrobe repo publishes both images under the
  commit's first 7 characters when its checks pass on `main`. The compose file
  comes out of the app image, so the two always fit together.
- In the container: `/opt/wardrobe` (`deploy.sh`, `current`, `previous`),
  `/etc/wardrobe/env` (DSN and time zone, mode 600, never overwritten),
  `/srv/wardrobe/data` (database and photos).

> **Postponed by the owner (2026-12-23): backups and security.** There are no
> firewall rules, no login and no backups. Anyone on the LAN or Tailscale can
> open it, and a lost disk loses the photos. The snapshots below are on the
> same disk: they undo an update, they are not a backup.

## Install

**Once, before the first install:** GitHub makes new packages private. When the
wardrobe repo's checks are green, open the settings of
[wardrobe-app](https://github.com/users/eiyanproject/packages/container/wardrobe-app/settings) and
[wardrobe-tagger](https://github.com/users/eiyanproject/packages/container/wardrobe-tagger/settings),
*Change visibility*, *Public*. The install checks this before it makes anything.

On **eiyan**, as root:

```bash
git -C /home/scripts/homelab pull --ff-only
/home/scripts/homelab/scripts/create-lxc.sh wardrobe          # plan, changes nothing
/home/scripts/homelab/scripts/create-lxc.sh wardrobe --yes
```

It stops, changing nothing, if CT 119 or its address is taken, or if eiyan has
under 1.5 GB of memory available or under 2 GB on `local-lvm`, or if the images
are not public. Run it again
after a failure: done steps are skipped.

Then by hand:

1. **GlitchTip** (`http://192.168.0.117:8000`): make the project `wardrobe`,
   copy its DSN (Settings, Client Keys), then on eiyan run
   `pct exec 119 -- /opt/wardrobe/deploy.sh dsn` and paste it. It is not shown.
2. **Monitoring**, once per node:

   ```bash
   /home/scripts/monitoring/scripts/register-service.sh --ctid 201 --service wardrobe --target 192.168.0.119:8080 --yes   # on eiyan
   /home/scripts/monitoring/scripts/register-service.sh --ctid 200 --service wardrobe --target 192.168.0.119:8080 --yes   # on eiyan2
   ```

## Update and roll back

```bash
/home/scripts/homelab/scripts/update-lxc.sh wardrobe                    # what is new
/home/scripts/homelab/scripts/update-lxc.sh wardrobe --yes              # update
/home/scripts/homelab/scripts/update-lxc.sh wardrobe --rollback --yes   # back to the version before
```

An update snapshots CT 119 (`pre-ansible-<time>`, newest 3 kept), downloads the
new images while the old version still runs, switches, and waits up to 3
minutes for `/readyz`. **If the new version does not answer, the old one is
started again by itself** and the update ends with an error that says so.

- The disk holds two versions. The one before the last is removed first.
- `--rollback` keeps the data and takes no snapshot. The database's own upgrades
  stay in place, which an older app ignores: each one must work with the version
  before it (a rule in the wardrobe repo).
- To put back everything, data included, on eiyan: the `pct rollback 119
  pre-ansible-...` line the update printed, **then `pct start 119`**. Clothes
  added after that snapshot are lost. Only needed when the app does not answer.
- Two general alerts can speak up here without harm: *full within 4 days* in the
  hours after an install or update, and *old snapshot* after 14 days without one.

## When something is wrong

- `pct exec 119 -- /opt/wardrobe/deploy.sh status`: the version that runs, the
  one before, and `/readyz` (database, photo folder, tagger).
- `http://192.168.0.119:8080/api/v1/debug/summary` and `/debug/errors`, or the
  GlitchTip project.
- Logs: VictoriaLogs on mon-eiyan (`hostname:wardrobe`), tags `wardrobe-app-1`
  and `wardrobe-tagger-1`; or `/var/log/messages` in the CT.
- Photos stay on "Looking at your photo": `pct exec 119 -- docker restart wardrobe-tagger-1`.
- Disk over 85%: `pct resize 119 rootfs +1G` on eiyan (it can't shrink).

## Security phase

When it comes: firewall rules like the wiki box's (`ensure_firewall` in
`scripts/create-wiki.sh`), a login, and a backup with a restore test.
