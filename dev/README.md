# The dev box

A copy of the platform box (CT 117) in Docker on the PC: the same Alpine with
OpenRC, the same Ansible role, run the same way. Changes are tested here end
to end before they go near Proxmox. Throwaway, privileged, never live.

    dev/run.sh up         build and start it
    dev/run.sh install    the real playbook against it (run again = an update)
    dev/run.sh check      the playbook in check mode
    dev/run.sh sh         a shell inside it
    dev/run.sh reset      throw it away, volumes too

From the PC: the panel on http://127.0.0.1:18080, GlitchTip on
http://127.0.0.1:18000 (localhost only).

## What differs from the real box

- **The OMV share** is a Docker volume at /mnt/omv (a mount point, as the
  share is). The SMB mount itself is only tested on the real box.
- **No monitoring**: `platform_vm_urls: []`, so a backup never writes its
  success time into the real VictoriaMetrics.
- **No log shipping** (`log_collector` empty) and no snapshots.
- **Proxmox itself** (`create-lxc.sh`, `pct`, the CT's capabilities) is not
  here; those are still tested by `tests/test_create_update.py` and on the
  host.

## Tested here so far (2026-12-11)

- the full install, and a rerun that changes only the runner image;
- panel `/readyz` ok (docker, glitchtip, omv);
- a backup with a throwaway age key, decrypted, and the restore test;
- the runner image: Ubuntu, setup-python's build installed the way the action
  does it (as the runner user, into `AGENT_TOOLSDIRECTORY`), venv + pip, the
  Docker socket.

# The wiki dev box

The wiki box (CT 118) the same way: `dev/run.sh wiki <up|install|check|sh>`.
From the PC: wiki-sync on http://127.0.0.1:18090 (status page and dev exec),
Syncthing on http://127.0.0.1:18384.

    dev/run.sh wiki up
    dev/run.sh wiki install
    dev/run.sh wiki login            a stand-in login, then the Outline API key
    dev/run.sh wiki vaults           dev/wiki-vaults (the Fixture vault) into /srv/vaults
    dev/run.sh wiki vaults "<dir>"   every vault under <dir>, e.g. the real ones

What differs from the real box:

- **The login**: a mock OIDC server inside the box stands in for Cloudflare
  Access (`dev/wiki-login.sh`, `/etc/wiki/oidc.env`); Outline's URL is
  `http://localhost:3000`, so the sign-in runs inside the box.
- **The vaults** are copied in, not received from the hub (no Syncthing peer).
- **Privileged**, unlike the real CT (unprivileged): Docker in an unprivileged
  LXC is only proven on the host.

Tested here (2026-12-11): install, a rerun that changes nothing, check mode;
the mock sign-in and the API key; the Fixture vault (links, an image, a code
block, a comment, a folder note), a rename that keeps the page, a delete; the
real vaults (17, 1,137 pages, first sync 4 min 48 s, then under a second);
the low-disk path that removes the old Outline image before pulling; dev exec.
2026-12-12: `scripts/wiki-pair.sh` against a stand-in hub Syncthing in the box
(pct and pvesh replaced by stand-ins): both sides paired, two folders and a
later third arrive receive-only in /srv/vaults and become Outline
collections; a rerun changes nothing.

**Save edits** needs the vault to be a Syncthing folder: add it in the dev
box's Syncthing first. `TestRealPages` (`services/wiki-sync/internal/merge`)
makes random edits to pages the real Outline wrote: copy the box's
`/var/lib/wiki-sync/{base,state.json}` and `/srv/vaults` into one folder and
set `WIKI_REAL` to it.

# The wardrobe dev box

The wardrobe box (CT 119) the same way: `dev/run.sh wardrobe <up|install|check|sh>`,
with a small registry inside it that stands in for ghcr.io.

    dev/run.sh wardrobe up
    dev/run.sh wardrobe images <commit>   build ../wardrobe as that version (40 characters, any)
    dev/run.sh wardrobe install           again with another commit = an update

From the PC: the app on http://127.0.0.1:18119. Privileged, unlike the real CT.
`dev/run.sh reset` throws away **every** dev box; for this one alone:
`docker compose -f dev/compose.yaml --profile wardrobe rm -sfv wardrobe wardrobe-registry`.
