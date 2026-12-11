# Importing the existing guests (HOME-9)

The import reads; nothing on the cluster changes. A plan that would destroy or
replace a guest is refused by the guard and must never be applied.

```bash
scripts/import-guests.sh                 # lists the guests it would import
scripts/import-guests.sh --yes           # generates definitions and docs/IMPORT-REPORT.md
scripts/import-guests.sh --yes --only 113,115   # a few at a time also works
```

It writes:

- `tofu/imports.tf`: one import block per guest
- `tofu/imported-<timestamp>.tf`: resource definitions OpenTofu generated
  from the running guests
- `tofu/imported-guests.tf`: the list the Ansible inventory is built from
- `docs/IMPORT-REPORT.md`: per guest, **clean** or what the plan would still change

## Fixing what the report lists

Generated definitions are a starting point. The usual fixes:

| Report says | Do |
|---|---|
| generation failed on an attribute (`IMPORT-GENERATE.log`) | delete that attribute from the generated block; it's usually computed by Proxmox |
| an attribute would change from the running value to null/default | write the running value into the block |
| **REPLACE** | find the attribute that forces it (template, disk storage, `unprivileged`) and either set it to the running value or add it to `lifecycle { ignore_changes = [...] }` in that block |
| something keeps drifting on its own (uptime-like, tags set elsewhere) | `lifecycle { ignore_changes = [...] }` |

Re-run `scripts/import-guests.sh --yes` (it keeps the definitions you edited
and only generates for guests still missing), or just `scripts/tofu.sh`.

When `scripts/tofu.sh` shows **only imports** (`N to import`, nothing to
create, update, delete or replace for those guests):

```bash
scripts/tofu.sh --yes     # records them in the encrypted state and pushes it
git add -A tofu docs && git commit -m "tofu: import guests" && git push
```

## Guests that can't be described without a change

List them here with why, and leave them out with `--only` until resolved.

| Guest | Why |
|---|---|
| (none yet) | |

VM 101 (OMV) is imported **record-only**: `lifecycle { ignore_changes = all,
prevent_destroy = true }` in its block, because its data disk is passed
through from the host and the provider does not describe that reliably.
OpenTofu never changes or deletes it. Ansible can't configure inside it
(`pct exec` reaches containers only), so it's not in the inventory.

Generated blocks come with empty values the provider then refuses
(`entrypoint = ""`, `units = 0`, `affinity = ""`, `hugepages = ""`,
`file_format = ""`): delete those lines; the running guest keeps its own
value.
