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
- **Pinned versions, at least two weeks old** when chosen: OpenTofu, the
  provider, collections, images (GlitchTip also by digest), tools in the
  workflows. Third-party actions are pinned by full commit SHA with the tag in
  a comment.
- **Nothing opens a port to the internet.** Public hostnames go Cloudflare
  Access -> tunnel -> OCI Caddy, with Access over the whole hostname. The
  runner dials out to GitHub; nothing reaches in.
- RAM is the limit (eiyan 7.4 GiB, eiyan2 15.5 GiB). Re-read free memory from
  VictoriaMetrics (192.168.0.200:8428) before sizing a guest.
- Every new service: an install/update path (Ansible role), `/metrics`
  registered with homelab-monitoring on both nodes, logs to journald (Docker
  log driver `journald`), backups with a restore test, an ENDPOINTS.md entry.
- No Claude API key and nothing paid. No AI step in CI.
- Every workflow has `workflow_dispatch`.
- New .sh files: `git update-index --chmod=+x` (authored on Windows).

## Tests

- `python -m unittest discover -s tests` - the host scripts' Python helpers.
- CI (`.github/workflows/ci.yml`): `tofu fmt`/`validate`, ansible-lint,
  shellcheck, these tests, Semgrep.
- `.github/workflows/samples.yml` runs every shared workflow on `examples/`;
  its manual cases prove each gate fails on a broken sample.
