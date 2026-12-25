# homelab

My home network, and the shared platform every other system in it runs on:
infrastructure as code for the guests, a self-hosted CI runner, error
tracking, a wiki, and a control panel. Built with Claude Code.

## The home network

> **Note:** every address below is a **dummy** (`192.168.10.0/24`) used for
> illustration. It shows the layout, not my real addresses.

```
                Internet
                   │
        Cloudflare (DNS, Access login, Tunnel)
                   │  outbound-only tunnel, no open ports
        Cloud VM (reverse proxy: Caddy, push alerts: ntfy)
                   │  Tailscale
 ┌─────────────────┴──────────────── LAN 192.168.10.0/24 ─────────┐
 │ Router / gateway            192.168.10.1                        │
 │ pve-1  Proxmox node (CPU-heavy)     192.168.10.11               │
 │ pve-2  Proxmox node (memory-heavy)  192.168.10.12               │
 │ NAS    OpenMediaVault (SMB shares)  192.168.10.20               │
 │ Guests (LXC containers / VMs)       192.168.10.100 – .250       │
 └─────────────────────────────────────────────────────────────────┘
```

| Piece | Role |
|---|---|
| 2-node Proxmox VE cluster | Runs ~20 LXC containers and VMs: media, photos, DNS ad-blocking, dashboards and my own apps |
| NAS | Storage and the target of nightly encrypted backups |
| Monitoring pair | One small box per node collecting metrics and logs ([homelab-monitoring](https://github.com/eiyanproject/homelab-monitoring)) |
| Platform box | CI runner, GlitchTip error tracking, control panel (this repo) |
| Wiki box | Outline wiki fed from my Obsidian notes (this repo) |
| Wardrobe | Clothes from photos and what to wear ([repo](https://github.com/eiyanproject/wardrobe), installed from this one) |
| Cloud VM | The only public entry point; Cloudflare Access sits in front of every hostname |

Design rules: **nothing opens a port to the internet**, no Proxmox HA on a
two-node cluster (it would fence itself), availability is handled in the
apps instead, and no secret value ever goes into git.

## What this repo does

- **OpenTofu** describes every guest; existing ones are imported, and a plan
  guard refuses any plan that would destroy a running guest.
- **Ansible** configures inside each container (base setup, logging, services).
- **Reusable CI workflows** (Python, Rust, Go, TypeScript, mutation tests) that
  my other repos call, run on a self-hosted, ephemeral GitHub Actions runner.
- **Control panel** (Go): backups, restore tests, runner control, update all
  systems in turn and stop at the first failure.
- **wiki-sync** (Go): writes my synced Obsidian vaults into Outline, and edits made in Outline back into the notes.

**Stack:** OpenTofu · Ansible · Go · Python · Bash · Docker · Alpine Linux ·
Proxmox VE · GitHub Actions

## Repository layout

| Folder | What's in it |
|---|---|
| [`tofu/`](tofu/) | OpenTofu definitions of the guests (state committed encrypted) |
| [`ansible/`](ansible/) | Roles and playbooks run inside the containers |
| [`services/`](services/) | The platform and wiki box services (panel, runner, GlitchTip, wiki, wiki-sync) |
| [`scripts/`](scripts/) | Host scripts: print a plan, change nothing until `--yes` |
| [`tests/`](tests/) | Python unittest suite for the host scripts and the update playbook |
| [`examples/`](examples/) | Tiny sample projects that prove each CI workflow passes and fails correctly |
| [`dev/`](dev/) | Local Docker copy of the platform for testing before touching a real host |
| [`docs/`](docs/) | Runbooks and the full technical write-up |
| `.github/workflows/` | The reusable CI workflows |

Full technical details: [docs/DETAILS.md](docs/DETAILS.md).
