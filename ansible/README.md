# ansible/

Configuration inside each container. Ansible runs on the Proxmox host and
reaches guests with `pct exec`, so containers need no SSH.

| Folder | Purpose |
|---|---|
| `roles/base/` | Every container: packages, time, logging shipped to the monitoring boxes |
| `roles/platform/` | The platform box: Docker, CI runner, GlitchTip, control panel |
| `roles/wiki/` | The wiki box: Outline and wiki-sync |
| `roles/wardrobe/` | The wardrobe box: the wardrobe app and its tagger |
| `playbooks/` | `base`, `platform`, `wiki`, `wardrobe`, and `update.yml`, which updates every system in turn and stops at the first failure |
| `inventory/` | Hosts, generated from the OpenTofu outputs |
| `update-systems.json` | The list of systems the update playbook walks through |
