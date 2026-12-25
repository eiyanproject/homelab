# services/

The software running on the two platform containers.

| Folder | Language | What it is |
|---|---|---|
| `panel/` | Go | Control panel: login (password + TOTP), backups, restore tests, runner pause/resume, "update all systems", JSON API and `/metrics` |
| `runner/` | Docker | Ephemeral self-hosted GitHub Actions runner image: one job per container, then thrown away |
| `glitchtip/` | Docker Compose | GlitchTip, a self-hosted Sentry-compatible error tracker for my apps |
| `platform/` | Bash | Nightly encrypted backup, restore test, clean-up and runner helpers |
| `wiki/` | Docker Compose | Outline wiki plus Syncthing receiving my notes |
| `wiki-sync/` | Go | Turns the synced Obsidian vaults into Outline pages |
| `wardrobe/` | Bash | Switches the wardrobe app between versions inside its container |
