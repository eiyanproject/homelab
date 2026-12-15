# homelab

The shared platform for the homelab (Plane project HOME, built from MON-20):

| Part | What | Runbook |
|---|---|---|
| `tofu/` | OpenTofu (bpg/proxmox) describing the guests; new guests come from `modules/lxc`, existing ones by import. State committed encrypted. | [docs/SETUP.md](docs/SETUP.md), [docs/IMPORT.md](docs/IMPORT.md), [docs/NEW-SYSTEM.md](docs/NEW-SYSTEM.md) |
| `ansible/` | In-guest configuration through `pct exec` on the node: the `base` role for every container, plus `platform` | [docs/SETUP.md](docs/SETUP.md) |
| `ansible/playbooks/update.yml` | Updates the owner's systems in turn, each with its own `update-lxc.sh` and after-update check; stops at the first failure (Command Center's "Update systems") | [docs/UPDATES.md](docs/UPDATES.md) |
| `.github/workflows/` | Reusable CI for Python, Rust, Go, TypeScript (+Playwright), weekly mutation tests, and this repo's own CI | [docs/CI.md](docs/CI.md) |
| `services/` | The platform box, CT 117 (Alpine): the self-hosted runner (`runner/`), GlitchTip (`glitchtip/`), the control panel (`panel/`, Go) and the backup / clean-up scripts (`platform/`) | [docs/PLATFORM.md](docs/PLATFORM.md) |
| `services/wiki`, `services/wiki-sync` | The wiki box, CT 118 (Alpine, eiyan): Outline + Syncthing receiving the vaults, and `wiki-sync` (Go) writing them into Outline | [docs/WIKI.md](docs/WIKI.md) |
| `scripts/` | Host scripts (plan until `--yes`) and their helpers | each script's `--help` |

Still to come in this project: the wiki's public hostname and Cloudflare
Access login (HOME-22); the box and the vault sync are built (HOME-21, 23).
Rolling the CI and OpenTofu into each system's own repo is the later
maintenance project.

Addresses and keys: [docs/ENDPOINTS.md](docs/ENDPOINTS.md). What waits on the owner: [docs/OPEN-ITEMS.md](docs/OPEN-ITEMS.md). Rules: [CLAUDE.md](CLAUDE.md).
