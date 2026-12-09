# Platform box Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the undeployed two-container layout (CT 117 runner, CT 118 GlitchTip) with one Alpine container, CT 117 `platform`, running the runner and GlitchTip on one Docker engine, plus a Go control panel with an API, encrypted backups to OMV, a disk guard, and monitoring.

**Architecture:** OpenTofu creates CT 117 (Alpine, 4 cores, 3 GiB, 12 GB); a host script binds the OMV share in. One Ansible role `platform` installs Docker, GlitchTip (compose), the runner image, the OpenRC services and the panel binary (built on the box). After the first run the panel owns the settings in SQLite and renders them into the files the services read; Ansible only seeds defaults.

**Tech Stack:** OpenTofu 1.13.10 + bpg/proxmox 0.123.1; Ansible (ansible-core 2.22.0, `community.proxmox.proxmox_pct_remote`); Alpine + OpenRC + busybox crond; Docker + compose; Go 1.26.11, `modernc.org/sqlite` v1.63.0 (as Command Center), `filippo.io/age`, `github.com/prometheus/client_golang`; bash; Python unittest for script tests.

**Spec:** `docs/superpowers/specs/2026-12-09-platform-box-design.md` (approved 2026-12-09). Requirement IDs in brackets refer to the Requirements Checklist report `Systems/homelab.md`.

## Global Constraints

- Host scripts print a plan and change nothing until `--yes`; `set -euo pipefail`; source `scripts/lib.sh`; run from `/home/scripts/homelab`.
- New third-party versions: pinned, at least two weeks old on the day picked; images by tag **and** digest; actions by full SHA.
- No secret value in git, logs, pages or API responses. Every new address, key or token goes into `docs/ENDPOINTS.md` in the same commit (what it is for, where it lives).
- New `.sh` files: `git update-index --chmod=+x <file>` after `git add`.
- Labels: GlitchTip containers `homelab.part=glitchtip`, CI containers `homelab.part=ci`. Nothing ever stops, kills or prunes `homelab.part=glitchtip` except an explicit "restart GlitchTip".
- Ports: GlitchTip `8000`, panel `8080`, LAN only.
- Paths: OMV in the CT at `/mnt/omv`; panel DB `/var/lib/platform/panel.db`; GlitchTip env `/etc/glitchtip/env`; data `/srv/glitchtip`; runner tokens `/etc/gh-runner/tokens`.
- Defaults (spec "Calls made"): events 30 days; 14 backups on OMV; backup 02:30, clean-up 03:30; guard upper 2.5 GB, lower 1.5 GB, resume after 5 min above upper; job caps 2048 MiB and 3 CPUs; clean-up removes CI images unused 3 days and build cache over 2 GB; audit kept 180 days.
- Validation ranges: events 1-90; backups kept 1-60; job memory 512-2560 MiB; job CPUs 1-4; floors 0.5-5 GB with lower < upper; clean-up days 1-30; times `HH:MM` 24 h; folders under `/mnt/omv`, no `..`; repos `owner/name` (`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`); the age recipient must parse.
- Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`; push to `main` after each task once its checks pass.

## Review Focus

1. **OMV is gone or the NFS mount hangs.** A stat on a dead NFS mount can block forever. Expect the panel and `/readyz` to keep answering, OMV shown "degraded" within 2 s. Test in Task 5 (`TestMountCheckTimesOut`).
2. **Free-space reading fails** (statfs error). Expect the guard to treat it as below the upper floor (pause runners, log it), never as "plenty". Test in Task 6 (`TestGuardFailsSafeOnReadError`).
3. **A settings PUT with an unknown field or a missing field.** Expect 400 for an unknown field; missing fields keep their current values (merge, then validate the whole). Test in Task 9 (`TestPutSettingsRejectsUnknownField`, `TestPutSettingsMergesMissing`).
4. **A TOTP code used twice** within its window (login or step-up). Expect the second use refused. Test in Task 4 (`TestTOTPReplayRefused`).
5. **Restore test with no local dump yet** (fresh box, or the first backup failed). Expect a clear "no local backup yet" result, recorded, not a crash. Test in Task 8 (`test_restore_test_without_dump`).

---

### Task 1: OpenTofu: CT 117 `platform` on Alpine, CT 118 removed, firewall

**Files:**
- Modify: `tofu/modules/lxc/main.tf`, `tofu/modules/lxc/variables.tf`
- Modify: `tofu/guests.tf`, `tofu/variables.tf`
- Modify: `scripts/setup-host.sh` (download the Alpine template too, write `alpine_template` into `tofu/site.auto.tfvars`)
- Modify: `scripts/pve-privs.py` (add the privilege firewall rules need, if any)

**Interfaces:**
- Produces: module inputs `keyctl` (bool, default false), `firewall_rules` (list of `{port = number, source = string, comment = string}`, default `[]`; when non-empty: firewall enabled, input policy `DROP`, output `ACCEPT`); root variable `alpine_template` (string); guest key `platform` with `os = "alpine"` in `output "guests"`.

- [ ] **Step 1:** In the module add `keyctl` to `features {}` and the firewall resources (`proxmox_virtual_environment_firewall_options` with `enabled = true`, `input_policy = "DROP"`; `proxmox_virtual_environment_firewall_rules` with one `ACCEPT` `tcp` rule per entry), both with `count = length(var.firewall_rules) > 0 ? 1 : 0`. Add `lifecycle { ignore_changes = [mount_point] }` on the container (bind mounts are set by root on the host, Task 2).
- [ ] **Step 2:** In `guests.tf` replace `runner` and `glitchtip` with one entry: `platform = { ctid = 117, node = "eiyan2", hostname = "platform", os = "alpine", cores = 4, memory_mb = 3072, swap_mb = 512, disk_gb = 12, nesting = true, keyctl = true, tags = ["ci", "monitoring"], firewall = [{port = 8000, source = "192.168.0.0/24", comment = "GlitchTip"}, {port = 8080, source = "192.168.0.0/24", comment = "panel"}] }`. Pass `template = each.value.os == "alpine" ? var.alpine_template : var.debian_template` and `os_type = each.value.os`; add `os = "debian"`, `keyctl = false`, `firewall = []` to the throwaway entry.
- [ ] **Step 3:** In `setup-host.sh` pick the newest `alpine-*-default` template from `pveam available --section system` whose release is at least two weeks old (print it in the plan), download it on every node, write `alpine_template = "local:vztmpl/<file>"`. Check `pve-privs.py`: if the bpg firewall resources need `VM.Config.Network` or `Sys.Modify`, add the narrowest one to the wanted list.
- [ ] **Step 4: Verify.** Run: `docker run --rm -v "$PWD:/w" -w /w ghcr.io/opentofu/opentofu:1.13.10 fmt -check -recursive tofu` then `... init -backend=false` and `validate` in `tofu/` (as CI does). Expected: no diff, `Success! The configuration is valid.` Run `python -m unittest discover -s tests`: all pass (gen-inventory reads `os` already).
- [ ] **Step 5: Commit** `tofu: one Alpine CT 117 platform with firewall; drop CT 118`.

### Task 2: Host script `scripts/platform-mount.sh`

**Files:**
- Create: `scripts/platform-mount.sh`
- Create: `tests/test_platform_mount.py`

**Interfaces:**
- Produces: `scripts/platform-mount.sh [--yes] [--storage omv-homelab] [--ctid 117]`. Exit 0 done or plan printed; 1 a check failed (message says which and what to do).

- [ ] **Step 1: Write the failing tests** (skip on Windows: `@unittest.skipIf(os.name == "nt", ...)`). Stub `pvesm`, `pct`, `stat`, `chown`, `mkdir` as scripts in a temp dir prepended to `PATH`, each appending its argv to a log file; set `HOMELAB_NO_PULL=1` and `HOMELAB_ROOT` to the temp dir.
  - `test_plan_only_changes_nothing`: without `--yes`, the output contains `pct set 117 -mp0 /mnt/pve/omv-homelab/platform,mp=/mnt/omv` and the log has no `pct set`, `mkdir` or `chown`.
  - `test_missing_storage_fails`: `pvesm status` stub without `omv-homelab` → exit 1, output contains `Datacenter → Storage → Add → NFS`.
  - `test_yes_creates_dirs_and_binds`: with `--yes`, the log has `mkdir -p` for `platform/backups` and `platform/glitchtip/uploads`, `chown -R 100000:100000`, then `pct set 117 -mp0 ...`, then `pct reboot 117`.
  - `test_already_bound_is_noop`: `pct config 117` stub prints the same `mp0` → no `pct set`, output says `already bound`.
- [ ] **Step 2:** Run `python -m unittest tests.test_platform_mount -v` (in WSL or CI): FAIL (no script).
- [ ] **Step 3:** Write the script with `lib.sh` (`require_pve_host`, `self_pull`, `say`, `die`). The storage must be `active` in `pvesm status`; the mount path is `/mnt/pve/<storage>`. Uid 100000 is the unprivileged CT's root; the runbook (Task 12) tells the owner to export the share with `all_squash`, `anonuid=100000`, `anongid=100000` if chown is refused on NFS.
- [ ] **Step 4:** Tests PASS; shellcheck clean (`koalaman/shellcheck:v0.11.0 -x`).
- [ ] **Step 5: Commit** (+x bit) `scripts: platform-mount.sh binds the OMV share into CT 117`.

### Task 3: Panel module, settings and validation, CI

**Files:**
- Create: `services/panel/go.mod` (module `github.com/eiyanproject/homelab/services/panel`, `go 1.26.11`)
- Create: `services/panel/internal/settings/settings.go`, `settings_test.go`
- Modify: `.github/workflows/ci.yml` (job `panel` calling `./.github/workflows/go.yml` with `working-directory: services/panel`, `coverage-min: 0` until Task 9 sets the measured number)

**Interfaces:**
- Produces:
  ```go
  type Settings struct {
      EventDays, BackupsKept, JobMemoryMiB, JobCPUs, CleanupUnusedDays int
      BackupTime, CleanupTime, AgeRecipient, BackupDir, UploadsDir string
      Repos []string
      GuardUpperGB, GuardLowerGB float64
  }
  func Defaults() Settings                 // Global Constraints defaults; BackupDir "/mnt/omv/backups", UploadsDir "/mnt/omv/glitchtip/uploads", AgeRecipient "", Repos ["eiyanproject/homelab"]
  func (s Settings) Validate() error        // returns *FieldError for the first bad field
  type FieldError struct{ Field, Message string }
  func Merge(cur Settings, patch json.RawMessage) (Settings, error) // DisallowUnknownFields; absent fields keep cur
  ```
  An empty `AgeRecipient` is valid (backups are refused until it is set; Task 8).
- [ ] **Step 1: Write failing table tests** `TestValidate`: `Defaults()` passes; each range edge from Global Constraints passes at the edge and fails one past it (`EventDays` 0/1/90/91 …); `GuardLowerGB 2.5, GuardUpperGB 2.5` fails; `BackupDir "/mnt/omv/../etc"` and `"/srv/x"` fail; `BackupTime "24:00"` and `"7:5"` fail; repo `"homelab"` fails; `AgeRecipient "age1notakey"` fails; a real recipient from `age.GenerateX25519Identity()` passes. `TestMergeKeepsAbsent`, `TestMergeRejectsUnknown`.
- [ ] **Step 2:** `go test ./...` in `services/panel` (Docker `golang:1.26`, the PC's Go is broken): FAIL.
- [ ] **Step 3:** Implement; age check with `age.ParseX25519Recipient`.
- [ ] **Step 4:** Tests PASS; `gofmt -l .` empty; `go vet ./...` clean.
- [ ] **Step 5: Commit** `panel: settings, validation and CI job`.

### Task 4: Store and access control

**Files:**
- Create: `services/panel/internal/store/store.go`, `store_test.go`
- Create: `services/panel/internal/auth/` (copy `command-center/internal/auth/auth.go` + its tests; keep the copyright/licence header; note the source commit in a comment)
- Create: `services/panel/internal/auth/access.go`, `access_test.go`

**Interfaces:**
- Consumes: `settings.Settings`, `settings.Defaults()`.
- Produces:
  ```go
  // store
  func Open(path string) (*Store, bool /*created*/, error) // seeds Defaults() only when created
  func (s *Store) Settings() (settings.Settings, error)
  func (s *Store) PutSettings(n settings.Settings, actor string) error   // keeps previous value + actor per key
  func (s *Store) Keys() ([]Key, error)
  func (s *Store) CreateKey(name string, actions []string) (plain string, err error) // stores sha256 only
  func (s *Store) KeyByToken(plain string) (Key, bool, error)
  func (s *Store) SetKeyEnabled(name string, on bool) error
  func (s *Store) Audit(actor, action, detail, ip string) error
  func (s *Store) AuditSince(t time.Time) ([]AuditRow, error)
  func (s *Store) PruneAudit(olderThan time.Duration) error
  func (s *Store) Owner() (Owner, bool, error); func (s *Store) SetOwner(o Owner) error
  func (s *Store) UseTOTPStep(step int64) (bool, error) // false if step <= last used
  type Key struct{ Name string; Actions []string; Enabled bool; LastUsed time.Time }
  // auth/access.go
  type Level int // LevelPublic, LevelRead, LevelOperate, LevelChange, LevelKeys
  type Caller struct{ Owner, SteppedUp bool; Key string; Actions []string }
  type Route struct{ Method, Pattern string; Level Level; Action string }
  func Allow(c Caller, r Route) bool
  func Middleware(routes []Route, resolve func(*http.Request) (*Caller, error), next http.Handler) http.Handler
  ```
  `Middleware`: public routes pass; `resolve` error → 401 (fail closed); no caller → 401 for **any** other path, known or not; caller + unknown route → 404; `!Allow` → 403. It puts the `Caller` in the request context (`auth.CallerFrom(ctx)`).
  `Allow`: read → owner or key with `read`; operate → owner, or key listing `r.Action`; change → owner with `SteppedUp`; keys → owner with `SteppedUp`, never a key; a disabled key never resolves (resolve returns nil).
- [ ] **Step 1: Write failing tests.** Store: `TestSeedOnlyWhenCreated` (open twice; second open after `PutSettings` keeps the change), `TestKeyStoredHashed` (DB column ≠ plain), `TestDisabledKeyNotFound`, `TestPruneAudit`. Access: `TestUnknownRouteUnauthenticated401`, `TestCommandCenterKey403OnChange`, `TestCommandCenterKey403OnKeys`, `TestCommandCenterKeyOperateListed200`, `TestCommandCenterKeyOperateUnlisted403`, `TestDisabledKey401`, `TestResolveErrorDenies`, `TestChangeNeedsStepUp`, **`TestTOTPReplayRefused`** (login with code at step N, again with the same code → refused, via `UseTOTPStep`).
- [ ] **Step 2:** FAIL. **Step 3:** Implement (`modernc.org/sqlite`, WAL, one migration on open). **Step 4:** PASS. **Step 5: Commit** `panel: store, owner login and access levels`.

### Task 5: System adapters

**Files:**
- Create: `services/panel/internal/system/system.go` (interfaces + real implementations shelling out with `exec.CommandContext`), `fake.go`, `system_test.go`

**Interfaces:**
- Produces:
  ```go
  type Docker interface {
      Ping(ctx) error
      Containers(ctx, part string) ([]Container, error) // by label homelab.part
      Kill(ctx, id string) error
      PruneCI(ctx, unused time.Duration, keepCacheBytes int64) error // only homelab.part=ci images + builder cache
      FinishedCI(ctx, since time.Time) ([]Finished, error) // docker events --filter label=homelab.part=ci --filter event=die
  }
  type Finished struct{ ID string; ExitCode int; At time.Time } // feeds platform_ci_jobs_total{result="ok"|"failed"}
  type Services interface{ Start, Stop, Restart(ctx, name string) error; Running(ctx, name string) (bool, error) } // rc-service
  type Runners interface {
      Set(ctx, repos []string, memMiB, cpus int) error // writes /etc/gh-runner/<o>__<r>.env, symlinks /etc/init.d/gh-runner.<o>__<r> -> gh-runner, rc-update add; removes services for repos no longer listed
      Pause(ctx) error; Resume(ctx) error; State(ctx) (RunnerState, error) // RunnerState: Idle, Busy, Paused, Down
  }
  type Disk interface{ Free(path string) (uint64, error) }
  type Mount interface{ Check(ctx) MountState } // MountState{Present, Writable bool; FreeBytes uint64; Err string}
  type Files interface{ WriteAtomic(path string, data []byte, mode os.FileMode) error; Read(path string) ([]byte, error) }
  type Container struct{ ID, Name, Part string }
  ```
  `Mount.Check` runs the stat and a test write in a goroutine with a **2 s** timeout; on timeout `Err = "timed out"`.
- [ ] **Step 1: Failing tests** with a fake exec runner: `TestRunnersSetRemovesOldRepo` (two repos → one: the old service is stopped, unlinked, `rc-update del`'d), `TestPruneCIOnlyTouchesCI` (the docker commands carry `label=homelab.part=ci`), **`TestMountCheckTimesOut`** (a stat that blocks → result within 2.5 s, `Err == "timed out"`), `TestWriteAtomicRenames`.
- [ ] **Step 2-4:** FAIL, implement, PASS. **Step 5: Commit** `panel: system adapters for Docker, OpenRC, runners, disk, OMV`.

### Task 6: Disk guard

**Files:**
- Create: `services/panel/internal/guard/guard.go`, `guard_test.go`

**Interfaces:**
- Consumes: `system.Disk`, `system.Docker`, `system.Runners`, `settings.Settings`.
- Produces: `func New(d system.Disk, dk system.Docker, r system.Runners, cfg func() settings.Settings, now func() time.Time) *Guard`; `func (g *Guard) Tick(ctx) State`; `func (g *Guard) Run(ctx, every time.Duration)`; `type State struct{ Tripped bool; Level string /* "ok", "upper", "lower" */; FreeBytes uint64; Trips int }`.
  Rules: free < upper → `Runners.Pause` + `Docker.PruneCI(3 days, 2 GB)`, `Trips++` on entering; free < lower → also `Docker.Kill` every `Containers(ctx, "ci")`; back above upper for **5 min** continuously → `Runners.Resume` (only if the guard paused it). Read error → treated as `upper`.
- [ ] **Step 1: Failing tests** driven by a fake disk and clock: `TestUpperPausesAndPrunes`, `TestLowerKillsOnlyCI` (fake has `ci` and `glitchtip` containers; only `ci` IDs killed), `TestResumesAfterFiveMinutesAbove`, `TestFlappingDoesNotResumeEarly` (above 4 min, dip, above 4 min → still paused), **`TestGuardFailsSafeOnReadError`**, `TestDoesNotResumeOwnerPause` (owner paused before the trip → guard leaves it paused).
- [ ] **Step 2-4.** **Step 5: Commit** `panel: disk guard`.

### Task 7: Operations and settings apply

**Files:**
- Create: `services/panel/internal/ops/ops.go`, `ops_test.go`

**Interfaces:**
- Consumes: Task 4 store, Task 5 adapters.
- Produces:
  ```go
  func (o *Ops) ApplySettings(ctx, next settings.Settings, actor string) error
  func (o *Ops) Do(ctx, action, actor string) (Result, error) // actions: backup_now, restore_test, cleanup_now, runner_pause, runner_resume, restart:glitchtip|runners|panel
  type Result struct{ OK bool; Message string }
  ```
  `ApplySettings` renders only what changed: `/etc/glitchtip/env` settings block (`GLITCHTIP_MAX_EVENT_LIFE_DAYS`) and `/opt/glitchtip/.env` (`GLITCHTIP_UPLOADS=<UploadsDir>`, read by compose for the uploads bind) → restart GlitchTip; `/etc/crontabs/root` block between `# BEGIN platform` / `# END platform` (backup and clean-up times) → reload crond; `Runners.Set` for repos/caps; `/etc/platform/backup.env` (age recipient, dirs, keep count). Each file written with `WriteAtomic`; if any restart fails, every changed file is put back, the restarts are run again, the store is **not** updated, and the error is returned. On success: `PutSettings` + `Audit`. `Do` runs the scripts from Task 8 (`/opt/platform/backup.sh`, `restore-test.sh`, `cleanup.sh`) with a 30 min timeout and audits the result.
- [ ] **Step 1: Failing tests:** `TestApplyRendersOnlyChanged`, `TestFailedRestartRollsBack` (fake restart fails → files equal the originals, store unchanged, error returned), `TestActionAudited`, `TestUnknownActionRejected`.
- [ ] **Step 2-4.** **Step 5: Commit** `panel: apply settings with rollback, actions`.

### Task 8: Backup, restore test and clean-up scripts

**Files:**
- Modify: `services/glitchtip/backup.sh`, `services/glitchtip/restore-test.sh`
- Create: `services/glitchtip/cleanup.sh` (moves to `services/platform/` along with the other two; update paths)
- Modify: `services/glitchtip/compose.yaml` (labels `homelab.part=glitchtip`; uploads bind `${GLITCHTIP_UPLOADS:-/mnt/omv/glitchtip/uploads}`; no `logging:` so the daemon's syslog driver applies)
- Create: `tests/test_platform_scripts.py`

**Interfaces:**
- Consumes: `/etc/platform/backup.env` from Task 7: `AGE_RECIPIENT`, `BACKUP_DIR`, `BACKUPS_KEPT`, `VM_URLS` (space-separated, `http://192.168.0.200:8428 http://192.168.0.201:8428`).
- Produces: exit codes 0 ok / 1 failed; metric `platform_backup_last_success_timestamp_seconds` (pushed only on full success); local copy `/srv/glitchtip/backups/latest.dump`.

- [ ] **Step 1: Failing tests** (skip on Windows; stub `docker`, `age`, `curl`, `date` on `PATH`):
  - `test_backup_refuses_without_recipient`: empty `AGE_RECIPIENT` → exit 1, message `set the age public key in the panel`.
  - `test_backup_writes_temp_then_renames`: the OMV dir ends with `glitchtip-<UTC stamp>.tar.age` and no `.part` file; the archive passed to `age -r` contains the dump, `/etc/glitchtip/env` and `panel.db`.
  - `test_backup_keeps_n`: 16 old files, `BACKUPS_KEPT=14` → 14 left, oldest removed.
  - `test_backup_omv_missing_keeps_local_and_fails`: `BACKUP_DIR` absent → `latest.dump` written, exit 1, no metric push.
  - **`test_restore_test_without_dump`**: no `latest.dump` → exit 1, output `no local backup yet`.
  - `test_cleanup_targets_ci_only`: the docker calls carry `label=homelab.part=ci` and `until=72h`; `builder prune --keep-storage 2gb`.
- [ ] **Step 2-4:** FAIL, implement (copy the panel DB with `sqlite3 /var/lib/platform/panel.db ".backup '<tmp>'"`, which is why Task 10 installs `sqlite`), PASS; shellcheck clean.
- [ ] **Step 5: Commit** (+x bits) `platform: encrypted backups to OMV, restore test, CI clean-up`.

### Task 9: HTTP: API, pages, health, metrics, CLI

**Files:**
- Create: `services/panel/internal/web/{router.go,api.go,pages.go,metrics.go,health.go}`, `web/templates/*.html`, `web/static/style.css` (take the look from Command Center's templates), `web_test.go`
- Create: `services/panel/cmd/platform-panel/main.go` (`serve` and `adduser`), `main_test.go`

**Interfaces:**
- Consumes: Tasks 3-7.
- Produces: routes from the spec's API table, plus pages `/`, `/storage`, `/backups`, `/glitchtip`, `/runner`, `/actions`, `/keys`, `/audit`, `/login`, `/logout`; public `/healthz`, `/readyz`, `/metrics`, `/login`, `/static/*`. `platform-panel serve --listen :8080 --db /var/lib/platform/panel.db`; `platform-panel adduser` prints the TOTP setup key on its own line.
  `/readyz`: Docker `Ping` ok and `GET http://127.0.0.1:8000/` answers below 500 within 2 s (`platform_part_up{part="glitchtip"}` uses the same check, every 30 s).
  Metrics names exactly as in the spec: `platform_build_info{version,commit}`, `platform_http_requests_total{route,code}`, `platform_http_request_duration_seconds{route}`, `platform_disk_free_bytes`, `platform_part_up{part}`, `platform_runner_state{state}`, `platform_ci_jobs_total{result}`, `platform_backup_last_success_timestamp_seconds`, `platform_disk_guard_trips_total`.
  Errors: `{"error":{"code":"...","message":"..."}}`; a panic or internal error → 500 with `code":"internal"`, detail only in the log. Forms carry a CSRF token; cookie `HttpOnly; SameSite=Strict`.
- [ ] **Step 1: Failing tests:** `TestReadyz200`, `TestReadyz503WhenDockerDown`, `TestReadyzDegradedWhenOMVMissing` (200, body `"degraded"`), `TestMetricsNames`, `TestStatusNeedsAuth`, **`TestPutSettingsRejectsUnknownField`** (400), **`TestPutSettingsMergesMissing`**, `TestPutSettingsInvalid400NamesField`, `TestInternalErrorIsGeneric` (no stack trace or path in body), `TestFormWithoutCSRF403`, `TestEscapesJobOutput` (`<script>` in a container name renders escaped), `TestAdduserPrintsKeyOnOwnLine`.
- [ ] **Step 2-4.** Set the CI `coverage-min` (Task 3) to the measured total, rounded down.
- [ ] **Step 5: Commit** `panel: API, pages, health and metrics`.

### Task 10: Ansible role `platform`

**Files:**
- Create: `ansible/roles/platform/{defaults,tasks,handlers,templates}/…`: `tasks/main.yml`, `tasks/docker.yml`, `tasks/glitchtip.yml`, `tasks/runner.yml`, `tasks/panel.yml`; templates `daemon.json.j2`, `gh-runner.initd.j2`, `platform-panel.initd.j2`, `rsyslog-docker.conf.j2` if base logging needs a rule for Docker's syslog tag
- Create: `ansible/playbooks/platform.yml`
- Delete: `ansible/roles/github_runner/`, `ansible/roles/glitchtip/`, `ansible/playbooks/runner.yml`, `ansible/playbooks/glitchtip.yml`, `services/runner/repos.txt`

**Interfaces:**
- Consumes: the base role (Alpine branch), `services/glitchtip/compose.yaml`, `services/platform/*.sh`, `services/runner/Dockerfile`, `services/panel/`.
- Produces: OpenRC services `docker`, `glitchtip` (compose up/down), `gh-runner` (multi-instance via symlinks, created by the panel), `platform-panel`; `/etc/docker/daemon.json` = `{"log-driver":"syslog","log-opts":{"tag":"{{.Name}}"},"builder":{"gc":{"enabled":true,"defaultKeepStorage":"2GB"}}}`; crond enabled.

- [ ] **Step 1:** Packages (Alpine names, verify with `apk search` on the chosen release): `docker`, `docker-cli-compose`, `docker-cli-buildx`, `age`, `sqlite`, `curl`, `openssl`. GlitchTip tasks as on `main` (secrets made once in the CT), `glitchtip_event_days` default **30**, seeding only. Runner tasks: build the image as on `main`; install `gh-runner.initd.j2` (`supervise-daemon`, `respawn_delay=5`, runs `docker run --rm --label homelab.part=ci --memory ${JOB_MEM} --cpus ${JOB_CPUS} …` from `/etc/gh-runner/${RC_SVCNAME#gh-runner.}.env`).
- [ ] **Step 2:** Panel tasks: copy `services/panel/` to `/opt/platform/panel-src`; build with `community.docker.docker_container` running `golang:1.26.11-alpine@sha256:<digest>` (`CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=… -X main.commit=…"`), output `/usr/local/bin/platform-panel`; then remove the golang image (`docker_image state=absent`). Rebuild only when the source checksum changed. `platform-panel.initd.j2` under `supervise-daemon`, output to syslog via `output_logger="logger -t platform-panel"`.
- [ ] **Step 3: Verify.** ansible-lint (production profile, pinned versions in Docker as in `docs/CI.md`) passes; `ansible-playbook --syntax-check playbooks/platform.yml` passes.
- [ ] **Step 4: Commit** `ansible: one platform role for the Alpine box; drop runner and glitchtip roles`.

### Task 11: Host scripts: runner tokens from the panel, snapshot before apply

**Files:**
- Modify: `scripts/runner-token.sh`, `scripts/ansible.sh`
- Create: `tests/test_host_scripts.py`

**Interfaces:**
- Consumes: `GET http://192.168.0.117:8080/api/v1/runner/repos` → `{"repos":["owner/name",…]}` with `Authorization: Bearer $PLATFORM_READ_KEY` (from `/etc/homelab/secrets.env`).
- Produces: `runner-token.sh` without the key → exit 1, `create the host-timer key in the panel (Keys) and save it as PLATFORM_READ_KEY`; `ansible.sh <playbook> --yes` runs `pct snapshot <ctid> pre-ansible-<UTC stamp>` for every target host first and prints the `pct rollback` command; snapshots older than the newest 3 `pre-ansible-*` are deleted.
- [ ] **Step 1: Failing tests** (stub `curl`, `pct`, `ssh`): `test_token_needs_read_key`, `test_token_reads_repos_from_panel`, `test_ansible_yes_snapshots_first`, `test_ansible_check_mode_no_snapshot`, `test_ansible_keeps_three_snapshots`.
- [ ] **Step 2-4:** FAIL, implement, PASS; shellcheck clean.
- [ ] **Step 5: Commit** `scripts: runner repos from the panel; snapshot before every ansible apply`.

### Task 12: Docs, secrets example, open items

**Files:**
- Create: `docs/PLATFORM.md` (replaces `docs/RUNNER.md`, `docs/GLITCHTIP.md`: install, the owner's hand steps from the spec incl. `adduser` and `PLATFORM_READ_KEY`, the NFS export options and uid 100000, the GlitchTip ntfy webhook, the rehearsal table with five empty rows, update and rollback, the monthly update routine with critical/high fixes in 14 days, the jobs table: job, when, depends on, failure signal, the targets and how to read the success measure, "Require approval for outside collaborators" on any public repo that registers)
- Create: `docs/OPEN-ITEMS.md` (one list: everything "Needs you" in Plane HOME, OMV's own snapshots of the share (owner, optional), CI.md's "still to prove") [SCOPE-04]
- Create: `secrets.env.example` (key names only: `PVE_API_TOKEN=`, `TOFU_STATE_PASSPHRASE=`, `GH_RUNNER_PAT=`, `PLATFORM_READ_KEY=`)
- Modify: `.gitignore` (+ `.env`, `secrets.env`), `docs/ENDPOINTS.md` (CT 117 `:8000`, `:8080`; remove CT 118; `PLATFORM_READ_KEY`, the Command Center key, the age key pair with the private half "owner's password manager only", the OMV share `omv-homelab`; accounts on the box), `README.md`, `docs/SETUP.md`, `docs/NEW-SYSTEM.md` (journald → syslog on Alpine), `CLAUDE.md` (Docker log driver rule: journald on Debian, syslog on Alpine)
- Delete: `docs/RUNNER.md`, `docs/GLITCHTIP.md`

- [ ] **Step 1:** Write them. Every address and key the earlier tasks added is in ENDPOINTS.
- [ ] **Step 2: Verify:** `grep -rn 'CT 118\|192.168.0.118\|repos.txt\|RUNNER.md\|GLITCHTIP.md' --exclude-dir=.git --exclude-dir=superpowers .` returns nothing.
- [ ] **Step 3: Commit** `docs: platform runbook, open items, secrets example`.

### Task 13: homelab-monitoring: alerts and SLO panel (its own repo)

**Files (in `Claudecode/homelab-monitoring`):**
- Modify: `config/grafana/provisioning/alerting/rules.yml` (five rules from the spec's alert table, each `summary` naming the action)
- Modify: the services dashboard JSON (a `/readyz` 30-day SLO panel: `avg_over_time(up{service="platform"}[30d])` against 0.99, and the budget left)

- [ ] **Step 1:** Read the repo's own rules and conventions first (its `CLAUDE.md`, existing rules like "catalog backup has not run"). Rules: `platform is not responding` (`max without(node)(up{service="platform"}) == 0` for 5m), `GlitchTip is down` (`platform_part_up{part="glitchtip"} == 0` for 10m), `platform backup has not run` (`(time() - max(platform_backup_last_success_timestamp_seconds)) > 172800`), `CI disk guard tripped` (`increase(platform_disk_guard_trips_total[10m]) > 0`), `runner offline` (`platform_runner_state{state=~"paused|down"} == 1` for 1h unless a guard trip in the last hour).
- [ ] **Step 2: Verify** with that repo's own checks (its CI / provisioning validation).
- [ ] **Step 3: Commit and push** in homelab-monitoring.

### Task 14: Whole-branch check

- [ ] **Step 1:** In homelab: `python -m unittest discover -s tests`; tofu fmt/validate; shellcheck on every `.sh`; ansible-lint; `go test ./...` + `govulncheck ./...` in `services/panel`. All pass.
- [ ] **Step 2:** Push; CI green on GitHub; run **Samples** once.
- [ ] **Step 3:** Update Plane HOME-12, 17, 19, 20 comments with the new layout (comments only; states stay "Needs you" until the owner's cluster run), and the Homelab project vault kick-off note's layout line.
- [ ] **Step 4:** Tell the owner the hand steps in order (`docs/PLATFORM.md`).
