# Outline wiki (CT 118) Implementation Plan

> Executed natively (owner's standing choice). Steps use checkbox syntax.

**Goal:** CT 118 `wiki` on eiyan: Outline + Postgres + Valkey + Syncthing in
Docker, the `wiki-sync` Go service (vaults -> Outline, dev exec API), installed
by Ansible, made and updated by host scripts. Cloudflare comes later.

**Spec:** `docs/superpowers/specs/2026-12-11-outline-wiki-design.md`

**Owner's scope for this round (2026-12-11):** build up to the install and
update scripts; a dev exec API Claude can use to debug; Cloudflare later;
disk 6 GB.

## Global Constraints

- Latest tags only (`outlinewiki/outline:latest`, `valkey/valkey:alpine`,
  `syncthing/syncthing:latest`, `golang:alpine`), Postgres `17-alpine`.
- No secret in git; generated secrets stay on the CT; ENDPOINTS.md rows.
- Host scripts: plan until `--yes`, resume where stopped, pull themselves.
- New .sh: `git update-index --chmod=+x`.
- Tested on the dev box before the owner runs anything.

## Review Focus

1. A note renamed in the vault keeps its Outline page (same id).
2. A link to a note that does not exist becomes plain text, never a broken API call.
3. Lost `state.json` rebuilds only collections the sync made (description marker).
4. Syncthing still writing (`.syncthing.*.tmp`) -> the pass waits.
5. Re-running the role changes nothing and never rewrites generated secrets.

## Tasks

### Task 1: wiki-sync (services/wiki-sync, stdlib only)

Files: `cmd/wiki-sync/main.go`, `internal/vault` (scan, render),
`internal/outline` (API client), `internal/sync` (pass, state), `internal/web`
(readyz, metrics, status, dev exec). Tests with an in-memory fake Outline
(httptest).

- [ ] vault scan: collections = top dirs; skip `.*`, `_tools`; folder note
      `X/X.md` is folder X's page; `.syncthing.*.tmp` anywhere = busy.
- [ ] render: drop frontmatter and `%%...%%`; `[[a]]`, `[[a|b]]`,
      `[[a#h]]`, `![[img]]`, `![](rel)`, `[t](rel.md)` resolved Obsidian-style.
- [ ] pass: collections, renames by hash, create parent-first, delete,
      move, write bodies when rendered hash differs; `force` rewrites all.
- [ ] state: JSON file, atomic write (spec said SQLite; JSON is the builder's
      call: no dependency, ~1,000 entries).
- [ ] change detection by polling (30 s scan of size+mtime) instead of fsnotify
      (builder's call: no dependency); a pass runs when two scans agree and
      nothing is busy; full pass 15 min; forced nightly at 03:30.
- [ ] HTTP: `/healthz`, `/readyz`, `/metrics`, `/status`, `POST /api/v1/sync`,
      `POST /api/v1/dev/exec` (only with `--dev-exec`, Bearer = dev key file).
- [ ] CLI: `serve`, `once [--force]`, `setkey` (stdin), `devkey` (make if
      missing, print), `version`.
- [ ] gofmt, vet, golangci-lint, tests in Docker; CI job with coverage gate.

### Task 2: Ansible role `wiki` + playbook + OpenTofu guest

- [ ] `tofu/guests.tf`: wiki, CT 118, eiyan, 2 cores, 1536 MB, 512 swap,
      **6 GB**, alpine, nesting+keyctl, firewall 3000/8090/8384/22000 from LAN.
- [ ] role: Docker via platform's docker tasks; `/opt/wiki/.env` secrets made
      once; optional `oidc.env`; compose (outline, postgres, valkey,
      syncthing host network); Syncthing defaults receive-only into
      `/srv/vaults`; wiki-sync built in golang:alpine; OpenRC services;
      dangling images pruned.

### Task 3: dev box wiki target

- [ ] `dev/compose.yaml` service `wiki-box`, fixture vault + read-only real
      vaults; inventory host `wiki`; `dev/run.sh wiki ...`; a mock OIDC
      login step that makes the Outline API key.
- [ ] Prove: install, rerun no changes, first sync, rename, delete, links,
      image, lost state, dev exec.

### Task 4: host scripts

- [ ] `scripts/create-wiki.sh`, `scripts/update-wiki.sh`;
      `create-lxc.sh wiki` / `update-lxc.sh wiki` hand over to them.
- [ ] Tests in `tests/test_create_update.py` style.

### Task 5: docs, commit, push

- [ ] `docs/WIKI.md`, ENDPOINTS.md, OPEN-ITEMS.md, README row, dev/README.md,
      CLAUDE.md test line; commit, push, CI green on the box's runner.
