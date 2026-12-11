import io
import tarfile
import unittest

from shellstub import ON_WINDOWS, Sandbox

BACKUP = "services/platform/backup.sh"
RESTORE = "services/platform/restore-test.sh"
CLEANUP = "services/platform/cleanup.sh"
RUNNERS = "services/platform/runners.sh"

AGE_STUB = r'''out=""
while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift 2 ;; *) shift ;; esac; done
cat > "$out"'''
SQLITE_STUB = r'''dest=$(printf '%s' "$2" | sed "s/^\.backup '\(.*\)'$/\1/")
echo PANELDB > "$dest"'''
DOCKER_STUB = r'''case "$*" in
  *pg_dump*) echo PGDUMP ;;
esac'''


def backup_sandbox(recipient="age1example", omv=True, kept=14, mounted=True):
    sb = Sandbox()
    sb.stub("age", AGE_STUB)
    sb.stub("sqlite3", SQLITE_STUB)
    sb.stub("docker", DOCKER_STUB)
    sb.stub("curl")
    omv_dir = sb.dir / "omv" / "backups"
    if omv:
        omv_dir.mkdir(parents=True)
    env_file = sb.dir / "backup.env"
    env_file.write_text(
        f'AGE_RECIPIENT={recipient}\nBACKUP_DIR={omv_dir}\nBACKUPS_KEPT={kept}\n'
        'VM_URLS="http://vm1:8428 http://vm2:8428"\n')
    gt_env = sb.dir / "glitchtip.env"
    gt_env.write_text("SECRET_KEY=x\n")
    env = {
        "PLATFORM_BACKUP_ENV": str(env_file),
        "PLATFORM_STATE": str(sb.dir / "state"),
        "PLATFORM_LOCAL": str(sb.dir / "local"),
        "GLITCHTIP_ENV_FILE": str(gt_env),
        "PANEL_DB": str(sb.dir / "panel.db"),
        "COMPOSE": "docker compose -f compose.yaml",
        # "/" is always a mount point; the sandbox folder never is.
        "OMV_ROOT": "/" if mounted else str(sb.dir / "omv"),
    }
    return sb, env, omv_dir


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class BackupTest(unittest.TestCase):
    def test_backup_refuses_without_recipient(self):
        sb, env, _ = backup_sandbox(recipient="")
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("set the age public key in the panel", r.stderr)
        self.assertTrue((sb.dir / "state" / "backup-last-result").read_text().startswith("failed "))

    def test_backup_writes_temp_then_renames(self):
        sb, env, omv = backup_sandbox()
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        files = sorted(p.name for p in omv.iterdir())
        self.assertEqual(len(files), 1, files)
        self.assertRegex(files[0], r"^glitchtip-\d{8}T\d{6}Z\.tar\.age$")
        # the stub age wrote the tar as-is: check what went in
        with tarfile.open(fileobj=io.BytesIO((omv / files[0]).read_bytes())) as t:
            names = sorted(n.lstrip("./") for n in t.getnames() if n not in (".", "./"))
        self.assertEqual(names, ["glitchtip.dump", "glitchtip.env", "panel.db"])
        self.assertEqual((sb.dir / "local" / "latest.dump").read_text(), "PGDUMP\n")
        self.assertIn("backup ok: glitchtip-", r.stdout)
        pushes = [c for c in sb.calls() if c.startswith("curl")]
        self.assertEqual(len(pushes), 2)
        self.assertIn("platform_backup_last_success_timestamp_seconds", pushes[0])
        self.assertTrue((sb.dir / "state" / "backup-last-success").exists())

    def test_backup_keeps_n(self):
        sb, env, omv = backup_sandbox(kept=14)
        for day in range(1, 17):
            (omv / f"glitchtip-202611{day:02d}T023000Z.tar.age").write_text("old")
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        left = sorted(p.name for p in omv.iterdir())
        self.assertEqual(len(left), 14)
        self.assertNotIn("glitchtip-20261101T023000Z.tar.age", left)

    def test_backup_makes_the_folder_the_owner_picked(self):
        sb, env, omv = backup_sandbox(omv=False)
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(any(p.name.endswith(".tar.age") for p in omv.iterdir()))

    def test_backup_folder_that_cannot_be_made_keeps_local_and_fails(self):
        sb, env, _ = backup_sandbox(omv=False)
        (sb.dir / "omv").write_text("a file where the folder should be")
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("can't be made or written", r.stderr)
        self.assertTrue((sb.dir / "local" / "latest.dump").exists())
        self.assertFalse(any(c.startswith("curl") for c in sb.calls()))
        self.assertFalse((sb.dir / "state" / "backup-last-success").exists())

    def test_backup_refuses_a_plain_folder_in_place_of_the_share(self):
        sb, env, omv = backup_sandbox(mounted=False)
        r = sb.run(BACKUP, env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("not mounted", r.stderr)
        self.assertEqual(list(omv.iterdir()), [])
        self.assertTrue((sb.dir / "local" / "latest.dump").exists())


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class RestoreAndCleanupTest(unittest.TestCase):
    # Review Focus 5: a restore test before any backup says so plainly.
    def test_restore_test_without_dump(self):
        sb = Sandbox()
        sb.stub("docker")
        r = sb.run(RESTORE, env={"PLATFORM_LOCAL": str(sb.dir / "local"), "PLATFORM_STATE": str(sb.dir / "state")})
        self.assertEqual(r.returncode, 1)
        self.assertIn("no local backup yet", r.stderr)
        self.assertFalse(any(c.startswith("docker") for c in sb.calls()))
        self.assertTrue((sb.dir / "state" / "restore-test-last-result").read_text().startswith("failed "))

    def test_cleanup_targets_ci_only(self):
        sb = Sandbox()
        sb.stub("docker")
        env_file = sb.dir / "cleanup.env"
        env_file.write_text("CLEANUP_UNUSED_HOURS=72\nKEEP_CACHE_BYTES=2147483648\n")
        r = sb.run(CLEANUP, env={"PLATFORM_CLEANUP_ENV": str(env_file), "PLATFORM_STATE": str(sb.dir / "state")})
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        self.assertEqual(calls, [
            "docker container prune -f --filter label!=homelab.part=glitchtip",
            "docker image prune -a -f --filter until=72h --filter label!=homelab.keep=1",
            "docker builder prune -a -f --max-used-space 2147483648",
        ])
        self.assertIn("cleanup ok", r.stdout)
        self.assertTrue((sb.dir / "state" / "cleanup-last-result").read_text().startswith("ok "))


# docker for runners.sh: `ps` lists the runner containers in $SB/names; `top`
# answers Runner.Worker for a name in $SB/busy, counting down $SB/busy_left
# polls before the job ends; `rm` takes the name out of $SB/names.
RUNNERS_DOCKER = r"""SB=$(dirname "$(dirname "$0")")
case "$1" in
  ps) cat "$SB/names" 2>/dev/null ;;
  top)
    if grep -qx "$2" "$SB/busy" 2>/dev/null; then
      left=$(cat "$SB/busy_left" 2>/dev/null || echo 0)
      if [ "$left" -gt 0 ]; then echo "$((left - 1))" > "$SB/busy_left"; echo "/opt/runner/bin/Runner.Worker spawnclient"; exit 0; fi
      grep -vx "$2" "$SB/names" > "$SB/n" || true; mv "$SB/n" "$SB/names"
    fi
    echo "/opt/runner/bin/Runner.Listener run" ;;
  rm) grep -vx "$3" "$SB/names" > "$SB/n" || true; mv "$SB/n" "$SB/names" ;;
esac"""


def runners_sandbox(names=(), busy=(), busy_polls=0):
    sb = Sandbox()
    sb.stub("docker", RUNNERS_DOCKER)
    sb.stub("sleep")
    (sb.dir / "names").write_text("".join(n + "\n" for n in names))
    (sb.dir / "busy").write_text("".join(n + "\n" for n in busy))
    (sb.dir / "busy_left").write_text(str(busy_polls))
    state = sb.dir / "state"
    env = {"PLATFORM_STATE": str(state), "DRAIN_EVERY": "15", "DRAIN_TIMEOUT": "60"}
    return sb, env, state


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class RunnersDrainTest(unittest.TestCase):
    def test_idle_runner_stops_at_once_and_resume_lifts_the_pause(self):
        sb, env, state = runners_sandbox(names=["gh-runner-a"])
        r = sb.run(RUNNERS, "drain", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("docker rm -f gh-runner-a", sb.calls())
        self.assertTrue((state / "runners-paused").exists())
        r = sb.run(RUNNERS, "resume", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse((state / "runners-paused").exists())
        self.assertFalse((state / "runners-paused-for-update").exists())

    def test_running_job_finishes_first(self):
        sb, env, state = runners_sandbox(names=["gh-runner-a"], busy=["gh-runner-a"], busy_polls=2)
        r = sb.run(RUNNERS, "drain", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("waiting for the running job: gh-runner-a", r.stdout)
        calls = sb.calls()
        self.assertEqual(sum(c.startswith("sleep") for c in calls), 2)
        last_sleep = max(i for i, c in enumerate(calls) if c.startswith("sleep"))
        # never removed while its job ran; only after the job ended
        self.assertNotIn("docker rm -f gh-runner-a", calls[:last_sleep])

    def test_job_past_the_limit_puts_things_back_and_fails(self):
        sb, env, state = runners_sandbox(names=["gh-runner-a"], busy=["gh-runner-a"], busy_polls=99)
        r = sb.run(RUNNERS, "drain", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("still running", r.stderr)
        self.assertFalse((state / "runners-paused").exists())
        self.assertFalse((state / "runners-paused-for-update").exists())

    def test_owner_pause_stays_through_an_update(self):
        sb, env, state = runners_sandbox()
        state.mkdir()
        (state / "runners-paused").write_text("owner\n")
        self.assertEqual(sb.run(RUNNERS, "drain", env=env).returncode, 0)
        r = sb.run(RUNNERS, "resume", env=env)
        self.assertIn("left as it is", r.stdout)
        self.assertTrue((state / "runners-paused").exists())

    def test_failed_update_rerun_still_resumes(self):
        sb, env, state = runners_sandbox()
        self.assertEqual(sb.run(RUNNERS, "drain", env=env).returncode, 0)
        # the update failed after the drain; the rerun drains again
        self.assertEqual(sb.run(RUNNERS, "drain", env=env).returncode, 0)
        sb.run(RUNNERS, "resume", env=env)
        self.assertFalse((state / "runners-paused").exists())


if __name__ == "__main__":
    unittest.main()
