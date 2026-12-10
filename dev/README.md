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
