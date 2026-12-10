# Setting up the host

Everything here runs on **one Proxmox node, as root** (eiyan is the natural
choice). Every script prints its plan and changes nothing until `--yes`.

## 1. The checkout (once)

The repo is public: fetching needs nothing. `create-lxc.sh` downloaded with
curl makes the checkout itself (docs/PLATFORM.md), and sets up the deploy key
below when the checkout can't push. By hand, for the other scripts:
OpenTofu pushes the encrypted state back, so the host needs a deploy key with
**write** access, used for pushing only.

```bash
ssh-keygen -t ed25519 -N '' -C "homelab@$(hostname)" -f /root/.ssh/homelab_deploy
cat /root/.ssh/homelab_deploy.pub
```

Add that public key in GitHub: **eiyanproject/homelab → Settings → Deploy
keys → Add deploy key**, tick **Allow write access**. Then:

```bash
cat >> /root/.ssh/config <<'EOF'
Host github-homelab
  HostName github.com
  User git
  IdentityFile /root/.ssh/homelab_deploy
  IdentitiesOnly yes
  StrictHostKeyChecking accept-new
EOF
mkdir -p /home/scripts && git clone https://github.com/eiyanproject/homelab.git /home/scripts/homelab
cd /home/scripts/homelab
git remote set-url --push origin github-homelab:eiyanproject/homelab.git
```

## 2. Tools, Proxmox token, passphrase

```bash
scripts/setup-host.sh          # plan
scripts/setup-host.sh --yes
```

It installs the newest OpenTofu and Ansible (and upgrades them on every run), creates the Proxmox user
`homelab-tofu@pve` with its role and API token, generates the state
passphrase, picks the Debian 13 template (downloading it on every node) and
commits `tofu/site.auto.tfvars`.

**Copy `TOFU_STATE_PASSPHRASE` from `/etc/homelab/secrets.env` into your
password manager.** Without it the committed state can't be read (the way
back is a fresh import).

## 3. First plan

```bash
scripts/tofu.sh                # plan only: should create CT 117 platform
```

## 4. Prove the LXC module (HOME-10)

```bash
scripts/tofu.sh -var throwaway=true --yes      # creates CT 199 tofu-throwaway
scripts/ansible.sh base --limit throwaway      # check mode
scripts/ansible.sh base --limit throwaway --yes
scripts/tofu.sh --yes                          # throwaway=false again: destroys CT 199
```

The guard allows that last destroy only because CT 199 carries the
`throwaway` tag.

## 5. Import the existing guests (HOME-9)

See [IMPORT.md](IMPORT.md).

## 6. Base playbook on every guest (HOME-11)

```bash
scripts/ansible.sh base        # --check --diff on every imported container
```

Read the diff. Expected: timezone, package upgrades, maybe rsyslog on a guest
that never got log shipping. To leave packages alone:
`scripts/ansible.sh base -e base_os_updates=false`. Apply with `--yes`, one
guest at a time with `--limit <name>` if you prefer.

## 7. The platform box (runner, GlitchTip, panel)

See [PLATFORM.md](PLATFORM.md): the hand steps, then `create-lxc.sh --yes`
(downloadable with curl), which runs `tofu.sh` and `ansible.sh platform` for
makes CT 117 with pct (privileged, so the panel can mount the OMV share),
runs `ansible.sh platform` and sets up its login and keys; the OMV share
after, in the panel (Settings → Storage). Updates: `scripts/update-lxc.sh --yes`.
