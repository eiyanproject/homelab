# Update button Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task (owner's rule: native, no subagents). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One Command Center button updates the owner's systems in turn, checks each one still works, and stops with a rollback command and an ntfy alert at the first failure.

**Architecture:** Each app repo gets a read-only `scripts/smoke.sh <base-url>` (curl + bash). Its `update-lxc.sh` runs it last; CI runs it against the dev copy. A homelab playbook `update.yml` runs each system's own `update-lxc.sh` on the node holding its CT, then its `smoke.sh`, one system at a time. A Command Center `host` action starts the playbook.

**Tech Stack:** bash, curl, Ansible (community.proxmox already installed by `setup-host.sh`), Command Center `actions.yaml`.

**Spec:** `docs/superpowers/specs/2026-12-15-update-button-design.md`

## Global Constraints

- `smoke.sh` is read-only: GET requests only, no login, no writes.
- Contract: `scripts/smoke.sh <base-url>`; one line per check, `ok <check>` or `FAIL <check>: <why>`; exit 0 only if every check passed; health waits up to 60 s; every request `curl -fsS -m 10`.
- No automatic rollback anywhere new.
- No secret value in git; `NTFY_URL` lives only in `/etc/homelab/secrets.env` and is listed in `docs/ENDPOINTS.md` without its value.
- Always latest versions; Actions pinned by full SHA with the tag in a comment.
- New `.sh` files: `git update-index --chmod=+x`.
- Host-side runs are the owner's; everything is first run on a Docker dev copy.
- Systems in the playbook: learnbox, recipe-catalog, homelab-monitoring, homelab, in that order. Command Center is not.

## Review Focus

1. A system whose update script fails before `smoke.sh` (pull error, image build failure): the playbook must stop there and alert, not run the next system.
2. `-e only=<name>` with a name that isn't one of the four: refuse before touching anything.
3. App up but serving an error page with HTTP 200 on its main page: the main-page check must look for a marker string, not just the status.
4. `NTFY_URL` missing: run still completes, and says "alert skipped (no NTFY_URL)".
5. homelab-monitoring has two CTs: a failure on the standby must stop before the primary is touched.

## Shared check library

### Task 1: `smoke-lib` pattern (copied into each repo, not shared code)

Each repo's `smoke.sh` is self-contained (it's run from a bare checkout on a node). They share this shape, so write it once in homelab first and copy:

**Files:**
- Create: `homelab/scripts/smoke.sh`
- Test: `homelab/tests/test_smoke.py` (runs `smoke.sh` against a local `python -m http.server`-style stub; skipped off Linux like the other bash tests)

**Interfaces:**
- Produces, inside each `smoke.sh`: `check NAME URL [MARKER]`: GET, pass if 2xx and (when given) the body contains `MARKER`; `wait_health URL`: retry every 3 s up to 60 s; final summary line `smoke: N ok, M failed`.

- [ ] Step 1: tests: `test_all_ok` (stub serves every path → exit 0, 4 `ok` lines); `test_marker_missing` (main page 200 without marker → exit 1, `FAIL main-page`); `test_health_never_up` (no server → exit 1 after the wait, `FAIL health`, run under `SMOKE_WAIT=3` to keep it fast); `test_no_args` (exit 2, usage).
- [ ] Step 2: run, see them fail.
- [ ] Step 3: write homelab's `smoke.sh` for the panel: health `/readyz`; version: `/metrics` has `platform_build_info`; main page `/` with marker `· platform</title>`; real read: the panel's first unauthenticated `GET /api/v1/...` JSON endpoint (from `services/panel` routes).
- [ ] Step 4: tests pass; shellcheck clean.
- [ ] Step 5: dev copy: `dev/run.sh`, then `scripts/smoke.sh http://localhost:<dev panel port>` → exit 0.
- [ ] Step 6: `update-lxc.sh` runs `smoke.sh "$PANEL"` after the `/readyz` wait; on failure `die` with the failed check and the rollback command already printed. Commit + chmod.

## Per-app checks

Each of Tasks 2-5: same contract, its own checks, wired into its own `update-lxc.sh` and CI, tested on its dev copy, pushed, CI green.

### Task 2: learnbox
- Health `/readyz`; version `/metrics` contains `learnbox_build_info`; main page `/` marker from `web/` index title; read `GET /api/tracks` returns JSON array.
- `update-lxc.sh`: after the update, `pct exec` is not needed: run `smoke.sh http://$IP:8080` from the node.
- CI: if `ci.yml` starts the app, add a smoke step; if not, add a job step that starts the built binary and runs smoke against it.

### Task 3: recipe-catalog
- Health `/api/health`; version: field in `/api/health` (add `version` to it if missing, with a test, that's the only app code change in this plan); main page `/` marker from the SPA title; read `GET /api/search?q=chicken` returns `results`.
- Keep `smoke.py` (dev timing tool); `smoke.sh` is the after-update check.
- `update-lxc.sh`: base URL from the CT IP and `APP_PORT` in `$DIR/.env` (as its Health line already does).

### Task 4: homelab-monitoring
- Checks per CT: VictoriaMetrics `/health`, VictoriaLogs `/health`, Grafana `/api/health` (version in body), and a real read: VM `/api/v1/query?query=up` returns `"status":"success"`. Ports from `docker-compose.yml`.
- `update-lxc.sh` runs it against the CT it updated. No CI: run against `docker compose up` locally before push.

### Task 5: command-center
- Health `/readyz`; version from `/healthz` JSON `version`; main page `/` marker from the SPA title; read: `/healthz` already JSON — use the unauthenticated `/metrics` `cc_build_info` instead of a logged-in read (smoke has no login).
- `update-lxc.sh` runs it after its own `/readyz` wait; its binary rollback is unchanged. CI: run against `go run ./cmd/cc demo`.

## Playbook

### Task 6: `ansible/playbooks/update.yml` + `ansible.sh` changes

**Files:**
- Create: `ansible/playbooks/update.yml`, `ansible/update-systems.yml` (the system list)
- Modify: `scripts/ansible.sh` (skip the pre-run snapshot for `update`; pass `NTFY_URL` through), `scripts/gen-inventory.py` (add a `pve_nodes` group: node name → node IP from `cluster.json`, `ansible_connection: ssh`)
- Test: `tests/test_gen_inventory.py` (new case), `tests/test_update_playbook.py`

**Interfaces:**
- `update-systems.yml`: ordered list of `{name, repo, guests: [inventory host names], update_args, url}`; `url` may use `{{ guest_ip }}`.
- `-e only=<name>`: run one system; unknown name fails in the first task with `unknown system <name>; one of: ...`.

- [ ] Step 1: tests: inventory has `pve_nodes` with both nodes; `ansible-playbook --syntax-check update.yml`; `only=nope` fails with the message; a dry run (`--check`) lists the four systems in order.
- [ ] Step 2: implement: per system, per guest in order: on `guest_node` ensure `/home/scripts/<repo>` (clone if missing, as each script's standalone mode does), run `scripts/update-lxc.sh --ctid <vmid> --snapshot --yes <update_args>` (homelab: `update-lxc.sh --yes`), then `scripts/smoke.sh <url>`. `any_errors_fatal`, `serial`-free loop with `block/rescue`: rescue prints system, failed step, last 20 lines, and `curl -fsS -m 10 -d "<text>" "$NTFY_URL"` when set, else `alert skipped (no NTFY_URL)`; then fail.
- [ ] Step 3: tests pass; ansible-lint, shellcheck clean.
- [ ] Step 4: dev run: the homelab dev box can't host Proxmox; check with `--check` against the generated inventory and the stub-Proxmox harness `tests/` already uses for `ansible.sh`.
- [ ] Step 5: `docs/ENDPOINTS.md` (`NTFY_URL` row), `docs/PLATFORM.md` or a new `docs/UPDATES.md` (how to run, what a red run means, rollback), `secrets.env.example` (`NTFY_URL=`), OPEN-ITEMS (after-update checks done). Commit, push, CI green.

## Button

### Task 7: Command Center action

**Files:** Modify `command-center/deploy/actions.yaml`; test: the existing actions lint test (`go test ./internal/actions`) must load it.

- [ ] Step 1: add:
```yaml
- slug: update-systems
  name: Update systems
  icon: refresh-cw
  color: blue
  category: Maintenance
  executor: host
  command: ["/home/scripts/homelab/scripts/ansible.sh", "update", "--yes", "-e", "only={{ system }}"]
  targets: { kind: node, node: <node where setup-host.sh ran> }
  params:
    - name: system
      type: enum
      options: [all, learnbox, recipe-catalog, homelab-monitoring, homelab]
  danger: confirm
  timeout: 3600
```
  (`only=all` means every system.)
- [ ] Step 2: `go test ./internal/actions` and `go run ./cmd/cc demo`: the action shows under Maintenance with the dropdown.
- [ ] Step 3: commit, push, CI green. The owner reviews the action, then it ships with Command Center's next update.

## Owner's steps (after all tasks)

1. Add `NTFY_URL=...` to `/etc/homelab/secrets.env` on the node.
2. Run each updated `update-lxc.sh` once by hand (it pulls its new `smoke.sh`).
3. Update Command Center, press **Update systems** with one system first.
