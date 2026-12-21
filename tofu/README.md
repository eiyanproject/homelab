# tofu/

OpenTofu (with the `bpg/proxmox` provider) describing the containers and VMs
on the Proxmox cluster.

| File / folder | Purpose |
|---|---|
| `modules/lxc/` | The one module every new container is made from: unprivileged, started, one static IP |
| `guests.tf` | Guests created by OpenTofu |
| `imported-guests.tf`, `imports.tf` | Existing guests brought in by `import` (never re-created) |
| `host-guests.tf` | Guests made by host scripts (privileged features the API token can't set) |
| `variables.tf`, `site.auto.tfvars` | Node endpoint, gateway and other site settings |
| `state/` | The state file, committed **encrypted** |

Every plan is checked by `scripts/plan-guard.py`, which refuses anything that
would destroy or replace a running guest.
