# Update button: after-update checks + update playbook (design)

Approved by the owner 2026-12-15 ("Yes, go ahead").

## Why

The owner wants to update their own systems when they choose, from one
place, without stepping through each system's update script by hand, and
to know straight away if an update broke something. Not on a schedule:
the owner first said "auto update without me", then corrected it to "an
update when i want so i could trigger the playbook at wish".

## What the owner sees

Command Center -> Actions -> Maintenance -> **Update systems**.

- A choice: `all`, or one of `learnbox`, `recipe-catalog`,
  `homelab-monitoring`, `homelab`.
- Confirm, then the job's output streams live: each system's update, then
  its after-update check, one system at a time.
- The job ends green, or red naming the system, the failed check and the
  `pct rollback` command. The same goes to the phone through ntfy.

## Parts

1. **After-update check, `scripts/smoke.sh` in each app repo**
   (homelab, command-center, homelab-monitoring, learnbox, recipe-catalog).
   - `scripts/smoke.sh <base-url>`: read-only, curl + bash only, so it runs
     on a Proxmox node, in CI and on the workstation.
   - Checks: health (waits up to 60 s for it), running version reported,
     main page loads, one real read through the API. One line per check,
     `ok <check>` or `FAIL <check>: <why>`; exit 0 only if all pass.
   - recipe-catalog builds on its existing `scripts/smoke.py` idea but the
     check itself is `smoke.sh`, same contract as the others.
   - Each repo's `update-lxc.sh` runs it at the end and, on failure, names
     the failed check and prints the rollback command. **No automatic
     rollback** (command-center keeps its existing binary rollback on a
     dead `/readyz`; that is not new).
   - Each repo's CI runs it against the Docker dev copy where the repo's CI
     already starts one; homelab-monitoring has no CI, so its check is run
     against the dev copy by hand before push.
2. **`ansible/playbooks/update.yml` in homelab**, run as
   `scripts/ansible.sh update --yes [-e only=<system>]`.
   - Runs each system's own `update-lxc.sh --yes` (with `--snapshot` where
     the script takes it) on the node that holds its CT, then `smoke.sh`
     against the CT, one system at a time.
   - Order: learnbox, recipe-catalog, homelab-monitoring (standby, then
     primary), homelab (the CI box) last.
   - Command Center is **not** in it: updating it would restart the
     instance running the job. It keeps its own update path, and gets
     `smoke.sh` like the others.
   - On the first failure: stop, keep the snapshot, print and send the
     alert. ansible.sh's own pre-run snapshot is skipped for this
     playbook, since each update script snapshots its CT itself.
3. **ntfy alert**: the playbook reads `NTFY_URL` from
   `/etc/homelab/secrets.env` (mode 600, already loaded by `ansible.sh`;
   listed in `docs/ENDPOINTS.md`, never the value). The owner adds the line
   once. Without it the playbook prints that
   the alert was skipped; the red job is still there.
4. **Command Center action** in `deploy/actions.yaml`: executor `host`,
   only the node with the homelab checkout, an enum param for the system,
   `danger: confirm`, timeout long enough for all four (set from measured
   update times).

## Not in this

- No schedule or timer.
- catalog, web-video-editor, vault-loop, vnc-gateway: they join once each
  has a host-side `update-lxc.sh`.
- No automatic rollback.

## Approaches considered

- **Command Center button over the host command** (picked by the owner):
  reachable from the phone over Tailscale, output and history in Jobs.
- Host command only: nothing new, but needs a shell on the node.
- Button in the platform panel (CT 117): that box is itself updated.

## Constraints

Always latest versions; snapshots before change; nothing opened to the
internet; no secret values in git; host-side runs stay the owner's until
the action exists (Claude has no SSH to the nodes); validate on the dev
copy before asking the owner to run anything.
