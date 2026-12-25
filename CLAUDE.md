# homelab

The shared platform for the homelab: OpenTofu + Ansible for the guests, the
self-hosted GitHub Actions runner and the reusable CI workflows every system
repo calls, and the platform services (GlitchTip; Outline later). README.md
has the shape; docs/ has the runbooks.

## Rules

- **Host scripts print a plan and change nothing until `--yes`.** They run on
  the Proxmox host from the checkout in `/home/scripts/homelab`, pull
  themselves before applying, and say where they stopped on failure.
  Host-side runs are the owner's: Claude has no SSH to the nodes.
- **No Proxmox HA**, ever: two nodes, no QDevice. A node that loses quorum
  self-fences.
- **OpenTofu never destroys or replaces a running guest.** Every plan goes
  through `scripts/plan-guard.py`; a plan it refuses is never applied. Existing
  guests come in by import only. Only a guest tagged `throwaway` may be
  destroyed.
- **No secret value in git**, in any file, log or commit. Secrets live in
  `/etc/homelab/secrets.env` (mode 600) on the host, or inside the container
  that uses them. The OpenTofu state is committed **encrypted**
  (`tofu/versions.tf`); its passphrase is a secret.
- **Every address, key, token and webhook is listed in `docs/ENDPOINTS.md`**:
  what it is for and where the value lives, never the value. Update it in
  the same change.
- **Always the latest version, never a pin** (the owner's rule, for
  everything): images by their latest/stable tag (or a floating major or
  branch tag such as `ubuntu:latest`), OpenTofu and the provider with no
  version constraint and no lock file, collections and pip/npm tools
  unversioned. Downloads come from the official publisher and are checked
  against the publisher's own SHA-256 where it gives one. Two exceptions:
  GitHub Actions are pinned by full commit SHA of their newest release, tag in
  a comment (a moved tag runs inside CI with its secrets; Semgrep blocks
  tags) - bump them to the newest release when touching a workflow; and
  Postgres stays on its major (`postgres:17-alpine`), because a new major
  cannot open the old data until it is migrated.
- **Nothing opens a port to the internet.** Public hostnames go Cloudflare
  Access -> tunnel -> OCI Caddy, with Access over the whole hostname. The
  runner dials out to GitHub; nothing reaches in.
- RAM is the limit (eiyan 7.4 GiB, eiyan2 15.5 GiB). Re-read free memory from
  VictoriaMetrics (192.168.0.200:8428) before sizing a guest.
- **Shared storage is a setting of the system itself**, like the video
  editor's shares: the app has a Storage section (address, user, write-only
  password, test, mount/reconnect, three states, one try at start, no retry
  timer) and mounts the OMV SMB share inside its own CT. Such a CT is
  privileged with `nesting=1,mount=cifs`, made by its create-lxc.sh with
  `pct create` (root@pam only: OpenTofu's token can't set feature flags on a
  privileged CT) and listed in `tofu/host-guests.tf`. No host bind mounts.
- Every new service: an install/update path (Ansible role), `/metrics`
  registered with homelab-monitoring on both nodes, logs shipped by rsyslog
  (Docker log driver `journald` on Debian, `syslog` on Alpine/OpenRC), backups
  with a restore test, an ENDPOINTS.md entry.
- No Claude API key and nothing paid. No AI step in CI.
- Every workflow has `workflow_dispatch`.
- New .sh files: `git update-index --chmod=+x` (authored on Windows).
- The platform panel owns its settings (SQLite on the box); Ansible only
  installs and never writes a setting the panel renders.
- The panel (`services/panel`, Go): the owner's PC has a broken local Go, so
  run gofmt, vet, tests and golangci-lint in Docker (`golang:latest`,
  `golangci/golangci-lint:latest`).

## Tests

- **The dev box first** (`dev/run.sh`, dev/README.md): a copy of the platform
  box in Docker on the PC. Any change to the box is installed and checked
  there before the owner runs `update-lxc.sh`. Claude has full access to it.
  The wiki and wardrobe boxes have their own (`dev/run.sh wiki ...`,
  `dev/run.sh wardrobe ...`).
- `python -m unittest discover -s tests` - the host scripts and their Python
  helpers (the bash ones run on Linux only).
- `go test ./...` in `services/panel` (CI gate: 67 % coverage) and in
  `services/wiki-sync` (70 %).
- CI (`.github/workflows/ci.yml`): `tofu fmt`/`validate`, actionlint, ansible-lint,
  shellcheck, these tests, Semgrep.
- `.github/workflows/samples.yml` runs every shared workflow on `examples/`;
  its manual cases prove each gate fails on a broken sample.
