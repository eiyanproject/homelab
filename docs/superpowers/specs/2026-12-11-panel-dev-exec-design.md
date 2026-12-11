# Panel dev exec: Claude runs commands on the platform box (development only)

Approved approach: B (look and run commands), 2026-12-11.

## Why

While the platform box is in development, every check went "Claude asks, owner
pastes output". The owner wants Claude to confirm and fix things on the box
directly. Security is tightened later, once most of it works; until then this
is deliberately loose.

## Approaches

- **A. Look only**: fixed endpoints for logs, services, containers, files.
  Rejected: fixes still need a round-trip through the owner.
- **B. Look and run commands** (picked): one endpoint that runs any shell
  command as root on the box, behind its own key, removed when the security
  phase starts.
- **An MCP server** instead of the API: rejected, Claude can call the API with
  curl now; MCP adds setup and no ability.

## Design

- `POST /api/v1/dev/exec`, body `{"cmd": "...", "timeout_s": 60}`. Runs
  `sh -c cmd` as root on the box (the panel's own user). Answers
  `{"exit": n, "output": "...", "truncated": bool, "seconds": f}`; output is
  stdout+stderr together, capped at 1 MiB. Timeout default 60 s, at most
  1800 s; a timeout answers exit -1 with what was printed so far.
- Key: action `dev_exec`, a key made with
  `platform-panel addkey --name claude-dev --actions read,dev_exec`. Only a key
  carrying `dev_exec` may call it; logged-in browser users cannot.
- Every call goes into the panel's audit log with the command text (not the
  output).
- Switch: the panel flag `--dev-exec`, set from Ansible `platform_dev_exec`
  (default `true` during development). Without the flag the route does not
  exist (404). The security phase sets it to `false` and deletes the key.
- The key's value lives on the owner's PC in `homelab/.dev-panel-key`
  (git-ignored); docs/ENDPOINTS.md lists it, never the value.
- Tested on the dev box (`dev/run.sh`) first, where Claude makes its own key.

## Not in scope

- Running anything on the Proxmox hosts (create-lxc/update-lxc stay the
  owner's runs).
- Interactive shells or streaming output.

## Left to the builder

Handler and test layout in `internal/web`; the CLI change is only adding
`dev_exec` to addkey's allowed list.
