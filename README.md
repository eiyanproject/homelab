# homelab

The shared platform for the homelab (Plane project HOME, built from MON-20):

| Part | What | Runbook |
|---|---|---|
| `tofu/` | OpenTofu (bpg/proxmox) describing the guests; new guests come from `modules/lxc`, existing ones by import. State committed encrypted. | [docs/SETUP.md](docs/SETUP.md), [docs/IMPORT.md](docs/IMPORT.md), [docs/NEW-SYSTEM.md](docs/NEW-SYSTEM.md) |
| `ansible/` | In-guest configuration through `pct exec` on the node: the `base` role for every container, plus the runner and GlitchTip | [docs/SETUP.md](docs/SETUP.md) |
| `.github/workflows/` | Reusable CI for Python, Rust, Go, TypeScript (+Playwright), weekly mutation tests, and this repo's own CI | [docs/CI.md](docs/CI.md) |
| `services/runner/` | The self-hosted GitHub Actions runner: one ephemeral container per job on CT 117 | [docs/RUNNER.md](docs/RUNNER.md) |
| `services/glitchtip/` | GlitchTip error tracking on CT 118, nightly backup and restore test | [docs/GLITCHTIP.md](docs/GLITCHTIP.md) |
| `scripts/` | Host scripts (plan until `--yes`) and their helpers | each script's `--help` |

Still to come in this project: Outline and the vault sync (HOME-21 to 23).
Rolling the CI and OpenTofu into each system's own repo is the later
maintenance project.

Addresses and keys: [docs/ENDPOINTS.md](docs/ENDPOINTS.md). Rules: [CLAUDE.md](CLAUDE.md).
