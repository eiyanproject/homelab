# Addresses and keys

Every address, key, token and webhook this repo uses: what it is for and
where its value lives. **Never the value.** Update this in the same change
that adds, moves or removes one.

## Addresses

| Address | What | Set in |
|---|---|---|
| `https://<node>:8006/` | Proxmox API that OpenTofu talks to (the node `setup-host.sh` ran on) | `tofu/site.auto.tfvars` (`pve_endpoint`) |
| `192.168.0.1` | LAN gateway for new guests | `tofu/site.auto.tfvars` (`gateway`) |
| `192.168.0.117:8080` | CT 117 `platform`: the control panel (pages, JSON API `/api/v1/`, `/healthz`, `/readyz`, `/metrics`), LAN only. The runner on the same CT dials out to GitHub; no port | `scripts/create-lxc.sh` (made with pct), `tofu/host-guests.tf`, `ansible/roles/platform` |
| `192.168.0.117:8000` | CT 117 `platform`: GlitchTip web UI, Sentry ingest and `/metrics`, LAN only | `scripts/create-lxc.sh`, `services/glitchtip/compose.yaml` |
| OMV SMB share (`\\192.168.0.100\<share>`) | Mounted by the panel inside CT 117 at `/mnt/omv` (backups, GlitchTip uploads) | Panel → Settings → Storage (address); CT 117 `/var/lib/platform/panel.db`, `share` table |
| `192.168.0.118:3000` | CT 118 `wiki`: Outline (web, API `/api/`, `/_health`). LAN only, for the OCI Caddy (via Tailscale) and wiki-sync; its only sign-in works at the public hostname | `scripts/create-wiki.sh`, `tofu/host-guests.tf`, `services/wiki/compose.yaml` |
| `192.168.0.118:8090` | CT 118 `wiki`: wiki-sync (status page, `/healthz`, `/readyz`, `/metrics`, `POST /api/v1/sync`, `/api/v1/write-back`, `/api/v1/held/discard`, dev exec), LAN only | `ansible/roles/wiki` |
| `192.168.0.118:8384`, `:22000` | CT 118 `wiki`: Syncthing GUI/API, and the port the hub (CT 107, `192.168.0.36`) syncs the vaults in on | `services/wiki/compose.yaml`, `scripts/create-wiki.sh` (firewall) |
| `192.168.0.36:8384` | CT 107, the vault hub's Syncthing REST API: `scripts/wiki-pair.sh` (timer on eiyan) adds the wiki box and shares every folder with it | `scripts/wiki-pair.sh` (`HUB_SYNCTHING_URL`) |
| `https://wiki.eiyanproject.com` | The wiki's public hostname: Cloudflare Access -> tunnel -> OCI Caddy -> `192.168.0.118:3000`. **Not set up yet** (docs/WIKI.md) | Cloudflare dashboard, OCI Caddy; `wiki_url` in `ansible/roles/wiki/defaults` |
| `192.168.0.119:8080` | CT 119 `wardrobe`: the wardrobe app (pages, JSON API `/api/v1/`, `/healthz`, `/readyz`, `/metrics`). LAN and Tailscale, no login and no firewall rules yet (postponed by the owner) | `scripts/create-wardrobe.sh`, `tofu/host-guests.tf`, `ansible/roles/wardrobe` |
| `ghcr.io/eiyanproject/wardrobe-app`, `-tagger` | The wardrobe images, public; pulled by CT 119 on an update | the wardrobe repo's `release.yml`; `wardrobe_images` in `ansible/roles/wardrobe/defaults` |
| `192.168.0.199` | CT 199 `tofu-throwaway`, exists only while testing the LXC module (eiyan) | `tofu/guests.tf` (`-var throwaway=true`) |
| `192.168.0.201`, `192.168.0.200` | mon-eiyan / mon-eiyan2: VictoriaLogs syslog `:29514` (each node's guests ship to their own node) and VictoriaMetrics `:8428` (the platform backup's freshness is pushed to both) | `scripts/gen-inventory.py`, `ansible/roles/platform` (`ops.DefaultPaths` in the panel) |
| `https://api.github.com/repos/<repo>/actions/runners/registration-token` | Mints runner registration tokens | `scripts/runner-token.sh` |

## Keys and tokens

| Name | What it is for | Where the value lives |
|---|---|---|
| `PVE_API_TOKEN` | Proxmox API token `homelab-tofu@pve!tofu` (role `HomelabTofu`) used by OpenTofu | `/etc/homelab/secrets.env` (mode 600) on the Proxmox host that runs `scripts/tofu.sh`; created by `scripts/setup-host.sh` |
| `TOFU_STATE_PASSPHRASE` | Encrypts the OpenTofu state committed in `tofu/state/` | `/etc/homelab/secrets.env` on that host, plus the owner's password manager (copy it there by hand) |
| `GH_RUNNER_PAT` | Fine-grained GitHub token, **Administration: read and write** on the repos the runner serves (the panel's repo list), only to mint runner registration tokens | `/etc/homelab/secrets.env` on the Proxmox host; never enters the runner |
| Runner registration tokens | Short-lived (1 hour) tokens that register one ephemeral runner | CT 117 `/etc/gh-runner/tokens/<owner>__<repo>`, refreshed every 30 min by the host's `homelab-runner-token.timer` |
| Host deploy key | Lets the Proxmox host's checkout push the encrypted OpenTofu state (fetching is over public https); made by `create-lxc.sh` step 0 | `/root/.ssh/homelab_deploy` on the host; public half in GitHub → this repo → Settings → Deploy keys (write access) |
| GlitchTip `SECRET_KEY`, `POSTGRES_PASSWORD` | GlitchTip's Django secret and its database password | CT 117 `/etc/glitchtip/env` (mode 600), generated there by the Ansible role, never leaves the container |
| GlitchTip DSNs | Per-project ingest keys the apps' Sentry SDKs send with (the browser gets it from its own API and reports through that API, never to GlitchTip directly) | GlitchTip → project → Settings → Client Keys; each app keeps its own in its own `.env` (`SENTRY_DSN`). Projects so far: `web-video-editor` (`/opt/web-video-editor/.env` on 192.168.0.20) and `catalog` (catalog-api `deploy/.env` on 192.168.0.14) |
| Wardrobe `SENTRY_DSN` | The wardrobe app reports its errors to GlitchTip (project `wardrobe`) | CT 119 `/etc/wardrobe/env` (mode 600), entered with `deploy.sh dsn`; GlitchTip → project → Settings → Client Keys |
| ntfy token for GlitchTip alerts | Lets GlitchTip's alert webhook publish to the phone topic | In the webhook URL stored in GlitchTip → project → Alerts (see docs/PLATFORM.md) |
| `NTFY_URL` | The ntfy topic URL (with its token, if the topic has one) the update playbook posts a failed update to | `/etc/homelab/secrets.env` on eiyan2 (mode 600), added by the owner; read by `scripts/ansible.sh`, passed to curl with `no_log` (docs/UPDATES.md) |
| GlitchTip admin login | The owner's GlitchTip account | The owner's password manager |
| OMV share user and password | The OMV account the panel mounts the share with (write access to that share only) | Entered in Panel → Settings → Storage; stored in CT 117 `/var/lib/platform/panel.db` (mode 600), `share` table; never returned by the API or pages. Owner's copy: password manager |
| `PLATFORM_READ_KEY` | The panel's `host-timer` API key: reads `/api/v1/runner/repos` and nothing else; `runner-token.sh` uses it | `/etc/homelab/secrets.env` on the Proxmox host; only its sha256 is in the panel's database |
| Command Center's panel key | API key `command-center`: read + back up, restore test, clean up, pause/resume runners; no settings | Command Center's own `.env` (when its side is built); only its sha256 is in the panel's database |
| Claude's panel dev key (development only) | API key `claude-dev`: read + `dev_exec`, runs commands as root on CT 117 through `POST /api/v1/dev/exec` while `platform_dev_exec` is on; turned off in the security phase | The owner's PC, `homelab/.dev-panel-key` (git-ignored); only its sha256 is in the panel's database |
| Outline `SECRET_KEY`, `UTILS_SECRET`, `POSTGRES_PASSWORD` | Outline's session/signing secrets and its database password | CT 118 `/etc/wiki/env` (mode 600), generated there by the Ansible role, never leaves the container |
| Outline OIDC client ID and secret | Outline's login through Cloudflare Access (SaaS OIDC app). **Not set up yet** | Cloudflare Zero Trust -> the Access app; CT 118 `/etc/wiki/oidc.env` (mode 600) |
| Outline API key (wiki-sync) | The owner's Outline API key wiki-sync writes pages with | CT 118 `/etc/wiki-sync/api-key` (mode 600), saved with `wiki-sync setkey`; Outline -> Settings -> API |
| `HUB_SYNCTHING_API_KEY` | CT 107's Syncthing API key: `scripts/wiki-pair.sh` pairs the wiki box and shares the vaults with it (header `X-API-Key`, never on a command line) | `/etc/homelab/secrets.env` on eiyan (asked for once by `create-lxc.sh wiki`); CT 107's GUI -> Settings -> General |
| Syncthing device keys (CT 118) | Syncthing's own identity on the wiki box | CT 118 `/srv/wiki/syncthing/config` |
| Syncthing API key (CT 118) | wiki-sync switches a vault's folder between receive-only and send-and-receive, and asks for a scan after saving an Outline edit (header `X-API-Key`, on localhost) | CT 118 `/srv/wiki/syncthing/config/config.xml`, made by Syncthing |
| Claude's wiki dev key (development only) | Bearer key for wiki-sync's `POST /api/v1/dev/exec` (commands as root on CT 118) while `wiki_dev_exec` is on; turned off in the security phase | CT 118 `/etc/wiki-sync/dev-key` (mode 600, made by the role); the owner's PC `homelab/.dev-wiki-key` (git-ignored) |
| Panel owner login | Password (argon2id hash) and TOTP secret for the panel | Password and TOTP: the owner's password manager / authenticator; hashes in CT 117 `/var/lib/platform/panel.db` (mode 600) |
| Backup `age` key pair | Encrypts the nightly backups on OMV | Public key: panel settings (not secret). **Private key: the owner's password manager only** - the box can't read its own backups |

## Accounts on CT 117

| Account | What |
|---|---|
| `root` | No SSH; Ansible and the owner go through `pct exec` on the node |
| `runner` (uid 1001) | The job user inside the runner image; has the Docker socket, so jobs are root on the box (accepted risk, docs/PLATFORM.md) |
| GlitchTip superuser | The owner's GlitchTip account (password manager) |
| Panel owner | The one panel login (see above) |
| API keys | `host-timer`, `command-center`, `claude-dev` (see above); made with `platform-panel addkey` |
