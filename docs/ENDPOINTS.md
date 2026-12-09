# Addresses and keys

Every address, key, token and webhook this repo uses: what it is for and
where its value lives. **Never the value.** Update this in the same change
that adds, moves or removes one.

## Addresses

| Address | What | Set in |
|---|---|---|
| `https://<node>:8006/` | Proxmox API that OpenTofu talks to (the node `setup-host.sh` ran on) | `tofu/site.auto.tfvars` (`pve_endpoint`) |
| `192.168.0.1` | LAN gateway for new guests | `tofu/site.auto.tfvars` (`gateway`) |
| `192.168.0.117` | CT 117 `gh-runner`, self-hosted GitHub Actions runner (eiyan2). No inbound port: it dials out to GitHub | `tofu/guests.tf` |
| `192.168.0.118:8000` | CT 118 `glitchtip`, GlitchTip web UI, Sentry ingest and `/metrics` (eiyan2), LAN only | `tofu/guests.tf`, `ansible/roles/glitchtip` |
| `192.168.0.199` | CT 199 `tofu-throwaway`, exists only while testing the LXC module (eiyan) | `tofu/guests.tf` (`-var throwaway=true`) |
| `192.168.0.201`, `192.168.0.200` | mon-eiyan / mon-eiyan2: VictoriaLogs syslog `:29514` (each node's guests ship to their own node) and VictoriaMetrics `:8428` (GlitchTip backup freshness is pushed to both) | `scripts/gen-inventory.py`, `services/glitchtip/backup.sh` |
| `https://api.github.com/repos/<repo>/actions/runners/registration-token` | Mints runner registration tokens | `scripts/runner-token.sh` |

## Keys and tokens

| Name | What it is for | Where the value lives |
|---|---|---|
| `PVE_API_TOKEN` | Proxmox API token `homelab-tofu@pve!tofu` (role `HomelabTofu`) used by OpenTofu | `/etc/homelab/secrets.env` (mode 600) on the Proxmox host that runs `scripts/tofu.sh`; created by `scripts/setup-host.sh` |
| `TOFU_STATE_PASSPHRASE` | Encrypts the OpenTofu state committed in `tofu/state/` | `/etc/homelab/secrets.env` on that host, plus the owner's password manager (copy it there by hand) |
| `GH_RUNNER_PAT` | Fine-grained GitHub token, **Administration: read and write** on the repos in `services/runner/repos.txt`, only to mint runner registration tokens | `/etc/homelab/secrets.env` on the Proxmox host; never enters the runner |
| Runner registration tokens | Short-lived (1 hour) tokens that register one ephemeral runner | CT 117 `/etc/gh-runner/tokens/<owner>__<repo>`, refreshed every 30 min by the host's `homelab-runner-token.timer` |
| Host deploy key | Lets the Proxmox host's checkout pull this private repo and push the encrypted state | `/root/.ssh/homelab_deploy` on the host; public half in GitHub → this repo → Settings → Deploy keys (write access) |
| GlitchTip `SECRET_KEY`, `POSTGRES_PASSWORD` | GlitchTip's Django secret and its database password | CT 118 `/etc/glitchtip/env` (mode 600), generated there by the Ansible role, never leaves the container |
| GlitchTip DSNs | Per-project ingest keys the apps' Sentry SDKs send with | GlitchTip → project → Settings → Client Keys; each app keeps its own in its own `.env` (`SENTRY_DSN`) |
| ntfy token for GlitchTip alerts | Lets GlitchTip's alert webhook publish to the phone topic | In the webhook URL stored in GlitchTip → project → Alerts (see docs/GLITCHTIP.md) |
| GlitchTip admin login | The owner's GlitchTip account | The owner's password manager |
