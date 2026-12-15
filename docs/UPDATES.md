# Updating the systems

One run updates the owner's systems in turn and checks each one still works.
It happens only when the owner starts it: there is no schedule.

**Start it** from Command Center → Actions → Maintenance → **Update systems**
(pick `all` or one system, confirm), or on eiyan2 as root:

```bash
/home/scripts/homelab/scripts/ansible.sh update                   # plan only
/home/scripts/homelab/scripts/ansible.sh update --yes             # every system
/home/scripts/homelab/scripts/ansible.sh update --yes -e only=learnbox
```

## What it does

`ansible/playbooks/update.yml` goes through `ansible/update-systems.json` in
order: learnbox, recipe-catalog, homelab-monitoring (mon-eiyan, the standby,
before mon-eiyan2, the primary), homelab (this CI box) last. For each
container it runs that system's own `update-lxc.sh --yes` on the node that
holds it, over SSH. Every one of those scripts:

1. snapshots the container first,
2. updates it,
3. ends with the system's after-update check, `scripts/smoke.sh`: read-only,
   no login, one line per check (`ok <check>` / `FAIL <check>: <why>`).

The playbook clones or pulls the learnbox and recipe-catalog checkouts in
`/home/scripts/<repo>` first; homelab-monitoring and homelab pull their own.

Command Center is not in it (updating it would restart the instance running
the job): it keeps its own `update-lxc.sh`, which runs its check too.

## When one fails

The run stops at the first failure: nothing after it is touched. The job
ends red with the system, the `FAIL` line and the `pct rollback ...` command,
and the same goes to ntfy when `NTFY_URL` is in `/etc/homelab/secrets.env`
(otherwise it says "alert skipped (no NTFY_URL)"). **Nothing is rolled back by
itself**: the failed update stays in place until the owner rolls back or
fixes it.

## Adding a system

It needs a host-side `update-lxc.sh` that takes `--yes` (and `--snapshot`),
ends with its `scripts/smoke.sh`, and exits non-zero when that fails. Then
add it to `ansible/update-systems.json` and to the `system` choices of the
`update-systems` action in command-center's `deploy/actions.yaml`.
