# scripts/

Scripts run by hand on a Proxmox host, plus their Python helpers.

**Rule:** every host script prints what it would do and changes nothing until
it is run with `--yes`. After a failure, running it again carries on from the
step that stopped.

| Script | Purpose |
|---|---|
| `setup-host.sh` | One-time host prep: API token, secrets file, checkout |
| `create-lxc.sh`, `create-wiki.sh`, `create-wardrobe.sh` | Build the platform / wiki / wardrobe box end to end |
| `update-lxc.sh`, `update-wiki.sh`, `update-wardrobe.sh` | Update them, then run the after-update check |
| `smoke.sh` | Read-only health check after an update |
| `tofu.sh`, `plan-guard.py`, `plan-changes.py` | Run OpenTofu safely; refuse plans that destroy guests |
| `import-guests.sh`, `imported-guests.py`, `import-report.py` | Bring existing guests under OpenTofu |
| `gen-inventory.py` | Build the Ansible inventory |
| `runner-token.sh`, `wiki-pair.sh` | Timers: refresh runner tokens, pair the wiki with the note hub |
| `lib.sh` | Shared Bash helpers |
