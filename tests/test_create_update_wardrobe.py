"""scripts/create-lxc.sh wardrobe and scripts/update-lxc.sh wardrobe, against
stand-ins for Proxmox and the step scripts, and services/wardrobe/deploy.sh
(which runs inside CT 119) against a stand-in Docker."""
import os
import subprocess
import unittest

from shellstub import ON_WINDOWS, ROOT, Sandbox

CREATE = "scripts/create-lxc.sh"
UPDATE = "scripts/update-lxc.sh"
OLD, NEW = "a" * 40, "b" * 40


def sandbox(ct=False, name="wardrobe", ready=True, installed=True, taken=False, mem_kb=4_000_000, free_gb=50, ansible_ok=True, public=True):
    sb = Sandbox()
    st = sb.dir / "state"
    st.mkdir()
    for flag, on in (("ct", ct), ("ready", ready), ("installed", ct and installed)):
        if on:
            (st / flag).touch()
    steps = sb.dir / "steps"
    steps.mkdir()
    for step in ("setup-host.sh", "tofu.sh", "ansible.sh"):
        p = steps / step
        end = "exit 1" if step == "ansible.sh" and not ansible_ok else "true"
        p.write_text(f'#!/usr/bin/env bash\nprintf "%s\\n" "step {step} $*" >> "{sb.log}"\n{end}\n')
        p.chmod(0o755)
    sb.stub("hostname", "echo eiyan")
    sb.stub("git", 'case "$*" in *ls-remote*) echo "ccccccc1111 refs/heads/main" ;; esac')
    sb.stub("tofu")
    sb.stub("ping", "true" if taken else "exit 1")
    sb.stub("awk", f'case "$*" in *MemAvailable*) echo {mem_kb} ;; *) /usr/bin/awk "$@" ;; esac')
    sb.stub("pvesh", f"""
case "$2" in
  /cluster/resources)
    if [ -e "{st}/ct" ]; then echo '[{{"vmid": 119, "node": "eiyan", "type": "lxc", "name": "{name}"}}]'; else echo '[]'; fi ;;
  /nodes/eiyan/storage/local-lvm/status) echo '{{"avail": {free_gb * 1024**3}}}' ;;
  /nodes/eiyan/lxc/119/config) echo '{{"features": "keyctl=1,nesting=1", "hostname": "{name}"}}' ;;
esac""")
    sb.stub("pct", f"""
case "$*" in
  "status 119") echo "status: running" ;;
  "create 119 "*) touch "{st}/ct" ;;
  *"test -s /opt/wardrobe/current"*) [ -e "{st}/installed" ] ;;
esac""")
    sb.stub("curl", f'case "$*" in *ghcr.io/token*) echo \'{{"token":"t"}}\'; exit ;; *ghcr.io/v2*) exit {0 if public else 22} ;; esac; [ -e "{st}/ready" ] && case "$*" in *metrics*) echo \'wardrobe_build_info{{commit="def5678",version="1"}} 1\' ;; *readyz*) echo \'{{"status":"ok"}}\' ;; esac')
    opt = sb.dir / "opt"
    (opt / "venv" / "bin").mkdir(parents=True)
    ap = opt / "venv" / "bin" / "ansible-playbook"
    ap.write_text("#!/bin/sh\n")
    ap.chmod(0o755)
    sec = sb.dir / "secrets.env"
    sec.write_text("PVE_API_TOKEN=t\nTOFU_STATE_PASSPHRASE=p\n")
    os.chmod(sec, 0o600)
    env = {"HOMELAB_STEPS": str(steps), "HOMELAB_OPT": str(opt), "HOMELAB_SECRETS": str(sec),
           "HOMELAB_WAIT_STEP": "0", "HOME": str(sb.dir / "home")}
    return sb, env, st


def steps(sb):
    return [c[len("step "):] for c in sb.calls() if c.startswith("step ")]


def made(sb):
    return [c for c in sb.calls() if c.startswith("pct create")]


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class CreateWardrobeTest(unittest.TestCase):
    def setUp(self):
        self.tfvars = ROOT / "tofu" / "site.auto.tfvars"
        self.made = not self.tfvars.exists()
        if self.made:
            self.tfvars.write_text('gateway = "192.168.0.1"\nalpine_template = "local:vztmpl/alpine.tar.xz"\n')

    def tearDown(self):
        if self.made:
            self.tfvars.unlink()

    def test_plan_changes_nothing(self):
        sb, env, st = sandbox()
        r = sb.run(CREATE, "wardrobe", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("wardrobe box: CT 119", r.stdout)
        self.assertIn("TO DO", r.stdout)
        self.assertIn("plan only", r.stdout)
        self.assertEqual(steps(sb), [])
        self.assertEqual(made(sb), [])
        self.assertFalse((st / "ct").exists())

    def test_yes_makes_and_installs(self):
        sb, env, _ = sandbox()
        r = sb.run(CREATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["tofu.sh -refresh-only --yes", "ansible.sh wardrobe --yes"])
        for part in ("pct create 119 local:vztmpl/alpine", "--unprivileged 1", "--features nesting=1,keyctl=1",
                     "--cores 2", "--memory 768", "--swap 256", "--rootfs local-lvm:2",
                     "ip=192.168.0.119/24,gw=192.168.0.1", "--onboot 1"):
            self.assertIn(part, made(sb)[0])
        self.assertIn("the wardrobe box is up", r.stdout)

    def test_refuses_a_taken_number(self):
        sb, env, _ = sandbox(ct=True, name="other")
        for args in ([], ["--yes"]):
            r = sb.run(CREATE, "wardrobe", *args, env=env)
            self.assertEqual(r.returncode, 1)
            self.assertIn("CT 119 is already other", r.stderr)
        self.assertEqual(steps(sb), [])

    def test_refuses_a_taken_address(self):
        sb, env, _ = sandbox(taken=True)
        r = sb.run(CREATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("192.168.0.119 already answers", r.stderr)
        self.assertEqual(steps(sb) + made(sb), [])

    def test_refuses_without_room(self):
        for kw, say in (({"mem_kb": 1_400_000}, "memory"), ({"free_gb": 1}, "GB free")):
            sb, env, _ = sandbox(**kw)
            r = sb.run(CREATE, "wardrobe", "--yes", env=env)
            self.assertEqual(r.returncode, 1)
            self.assertIn(say, r.stderr)
            self.assertEqual(steps(sb) + made(sb), [])

    def test_refuses_before_the_images_are_public(self):
        sb, env, _ = sandbox(public=False)
        r = sb.run(CREATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("Public", r.stderr)
        self.assertEqual(steps(sb) + made(sb), [])

    def test_rerun_carries_on(self):
        # The CT is there (so its address answers) but the install stopped half-way.
        sb, env, _ = sandbox(ct=True, installed=False, taken=True, mem_kb=1_000_000)
        r = sb.run(CREATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["tofu.sh -refresh-only --yes", "ansible.sh wardrobe --yes"])
        self.assertEqual(made(sb), [])

    def test_not_ready_says_run_again(self):
        sb, env, _ = sandbox(ready=False)
        r = sb.run(CREATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script again", r.stderr)


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class UpdateWardrobeTest(unittest.TestCase):
    def test_plan_changes_nothing(self):
        sb, env, _ = sandbox(ct=True)
        r = sb.run(UPDATE, "wardrobe", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh wardrobe"])
        self.assertIn("def5678", r.stdout)
        self.assertIn("ccccccc", r.stdout)

    def test_yes_updates(self):
        sb, env, _ = sandbox(ct=True)
        r = sb.run(UPDATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh wardrobe --yes"])
        self.assertIn("readiness:", r.stdout)

    def test_failed_update_that_went_back_needs_nothing(self):
        sb, env, _ = sandbox(ct=True, ansible_ok=False)
        r = sb.run(UPDATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("def5678 is running", r.stderr)
        self.assertNotIn("pct rollback", r.stderr)

    def test_failed_update_that_is_down_points_at_the_snapshot(self):
        sb, env, _ = sandbox(ct=True, ansible_ok=False, ready=False)
        r = sb.run(UPDATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("pct rollback", r.stderr)
        self.assertIn("pct start 119", r.stderr)

    def test_refuses_another_guest(self):
        sb, env, _ = sandbox(ct=True, name="other")
        for args in ([], ["--yes"], ["--rollback", "--yes"]):
            r = sb.run(UPDATE, "wardrobe", *args, env=env)
            self.assertEqual(r.returncode, 1)
            self.assertIn("CT 119 is other", r.stderr)
        self.assertEqual(steps(sb), [])
        self.assertFalse(any(c.startswith("pct") for c in sb.calls()))

    def test_rollback_goes_to_the_version_before(self):
        sb, env, _ = sandbox(ct=True)
        r = sb.run(UPDATE, "wardrobe", "--rollback", env=env)
        self.assertIn("plan only", r.stdout)
        self.assertFalse(any("deploy.sh rollback" in c for c in sb.calls()))
        r = sb.run(UPDATE, "wardrobe", "--rollback", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("pct exec 119 -- /opt/wardrobe/deploy.sh rollback", sb.calls())
        self.assertEqual(steps(sb), [])

    def test_without_the_ct(self):
        sb, env, _ = sandbox()
        r = sb.run(UPDATE, "wardrobe", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("create-lxc.sh wardrobe", r.stderr)


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class DeployTest(unittest.TestCase):
    """The app answers with the commit that runs, unless its commit is in broken."""

    def box(self, newest=NEW, current=None, previous=None, broken=()):
        sb = Sandbox()
        self.home = sb.dir / "home"
        self.home.mkdir()
        self.running = sb.dir / "running"
        for name, tag in (("current", current), ("previous", previous)):
            if tag:
                (self.home / name).write_text(tag[:7] + "\n")
                (self.home / f"compose-{tag[:7]}.yaml").write_text("services: {}\n")
        tags = [t[:7] for t in (current, previous) if t]
        (sb.dir / "images").write_text("".join(f"ghcr.io/eiyanproject/wardrobe-{i}:{t}\n" for t in tags for i in ("app", "tagger")))
        if current:
            self.running.write_text(current[:7])
        env_file = sb.dir / "env"
        env_file.write_text("SENTRY_DSN=\n")
        sb.stub("docker", f"""
case "$1 $2" in
  "pull "*) for a in "$@"; do case "$a" in ghcr*) echo "$a" >> "{sb.dir}/images" ;; esac; done ;;
  "image inspect") case "$*" in *revision*) echo {newest} ;; esac ;;
  "create "*) echo box1 ;;
  "images "*) cat "{sb.dir}/images" 2>/dev/null ;;
  "cp "*) echo "services: {{}}" > "$3" ;;
  "compose "*) case "$*" in *" up "*) printf %s "$WARDROBE_TAG" > "{self.running}" ;; esac ;;
esac""")
        broken = " ".join(b[:7] for b in broken)
        sb.stub("curl", f"""
now=$(cat "{self.running}" 2>/dev/null)
for b in {broken}; do [ "$b" = "$now" ] && exit 22; done
case "$*" in *metrics*) echo "wardrobe_build_info{{commit=\\"$now\\",version=\\"1\\"}} 1" ;; *) echo '{{"status":"ok"}}' ;; esac""")
        self.env = {"WARDROBE_HOME": str(self.home), "WARDROBE_ENV": str(env_file), "WARDROBE_WAIT": "2", "WARDROBE_WAIT_STEP": "0.2"}
        return sb

    def state(self):
        return [(self.home / n).read_text().strip() if (self.home / n).exists() else None for n in ("current", "previous")]

    def deploy(self, sb, *args):
        return sb.run("services/wardrobe/deploy.sh", *args, env=self.env)

    def test_first_install(self):
        sb = self.box()
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.state(), ["bbbbbbb", None])
        self.assertIn("docker pull -q ghcr.io/eiyanproject/wardrobe-tagger:bbbbbbb", sb.calls())

    def test_update_keeps_the_version_before(self):
        sb = self.box(current=OLD, previous="9" * 40)
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("updated", r.stdout)
        self.assertEqual(self.state(), ["bbbbbbb", "aaaaaaa"])
        calls = sb.calls()
        gone = next(n for n, c in enumerate(calls) if "image rm" in c and "9999999" in c)
        pulled = next(n for n, c in enumerate(calls) if c.endswith("wardrobe-tagger:bbbbbbb") and " pull " in c)
        self.assertLess(gone, pulled, "three versions on a 2 GB disk")
        self.assertFalse(any("image rm" in c and "aaaaaaa" in c for c in calls))
        self.assertFalse((self.home / "compose-9999999.yaml").exists())

    def test_nothing_new(self):
        sb = self.box(newest=OLD, current=OLD, previous="9" * 40)
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("nothing new", r.stdout)
        self.assertEqual(self.state(), ["aaaaaaa", "9999999"])
        self.assertFalse(any("image rm" in c and "9999999" in c for c in sb.calls()))

    def test_goes_back_by_itself(self):
        sb = self.box(current=OLD, broken=[NEW])
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 1)
        self.assertIn("went back to aaaaaaa", r.stderr)
        self.assertEqual(self.running.read_text(), "aaaaaaa")
        self.assertEqual(self.state()[0], "aaaaaaa")

    def test_failed_version_leaves_no_images_and_a_way_back(self):
        sb = self.box(current=OLD, previous="9" * 40, broken=[NEW])
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 1)
        (sb.dir / "images").write_text("")
        self.assertTrue(any("image rm" in c and "tagger:bbbbbbb" in c for c in sb.calls()))
        self.assertFalse((self.home / "compose-bbbbbbb.yaml").exists())
        r = self.deploy(sb, "rollback")   # its images are fetched again
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.state(), ["9999999", "aaaaaaa"])

    def test_leftovers_go_before_a_new_version_comes(self):
        sb = self.box(current=OLD)
        (sb.dir / "images").write_text("ghcr.io/eiyanproject/wardrobe-tagger:7777777\nghcr.io/eiyanproject/wardrobe-app:aaaaaaa\nother:7777777\n")
        self.assertEqual(self.deploy(sb, "update").returncode, 0)
        gone = [c for c in sb.calls() if "image rm" in c]
        self.assertIn("docker image rm ghcr.io/eiyanproject/wardrobe-tagger:7777777", gone)
        self.assertFalse(any("aaaaaaa" in c or "other" in c for c in gone))

    def test_failed_pull_leaves_the_old_one_running(self):
        sb = self.box(current=OLD)
        p = sb.bin / "docker"
        p.write_text(p.read_text().replace('case "$1 $2" in', 'case "$*" in *pull*app:b*) exit 1 ;; esac\ncase "$1 $2" in', 1))
        r = self.deploy(sb, "update")
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(self.state()[0], "aaaaaaa")
        self.assertEqual(self.running.read_text(), "aaaaaaa")
        after = sb.calls()[-6:]
        self.assertTrue(any("image rm" in c and "bbbbbbb" in c for c in after), after)

    def test_refuses_a_nearly_full_disk(self):
        sb = self.box(current=OLD)
        sb.stub("df", "printf 'x\\n/dev/x 2000 1700 300 85%% /\\n'")
        r = self.deploy(sb, "update")
        self.assertEqual(r.returncode, 1)
        self.assertIn("pct resize 119", r.stderr)
        self.assertFalse(any("pull" in c and "tagger" in c for c in sb.calls()))

    def test_broken_first_install(self):
        r = self.deploy(self.box(broken=[NEW]), "update")
        self.assertEqual(r.returncode, 1)
        self.assertIn("no version before it", r.stderr)
        self.assertEqual(self.state(), [None, None])

    def test_both_versions_broken(self):
        r = self.deploy(self.box(current=OLD, broken=[OLD, NEW]), "update")
        self.assertEqual(r.returncode, 1)
        self.assertIn("does not answer either", r.stderr)
        self.assertEqual(self.state()[0], "aaaaaaa")

    def test_rollback_and_back_again(self):
        sb = self.box(current=NEW, previous=OLD)
        r = self.deploy(sb, "rollback")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.state(), ["aaaaaaa", "bbbbbbb"])
        self.assertEqual(self.running.read_text(), "aaaaaaa")

    def test_rollback_without_a_version_before(self):
        r = self.deploy(self.box(current=NEW), "rollback")
        self.assertEqual(r.returncode, 1)
        self.assertIn("no version before", r.stderr)

    def test_dsn_is_never_shown(self):
        sb = self.box(current=OLD)
        dsn = "http://key@192.168.0.117:8000/3"
        r = subprocess.run(["bash", str(ROOT / "services/wardrobe/deploy.sh"), "dsn"], input=dsn + "\n",
                           capture_output=True, text=True, timeout=30,
                           env={**os.environ, **self.env, "PATH": f"{sb.bin}:{os.environ['PATH']}"})
        self.assertEqual(r.returncode, 0, r.stderr)
        env = (sb.dir / "env").read_text()
        self.assertEqual(env.count("SENTRY_DSN="), 1)
        self.assertIn(f"SENTRY_DSN={dsn}\n", env)
        self.assertEqual((sb.dir / "env").stat().st_mode & 0o777, 0o600)
        self.assertNotIn("key@", r.stdout + r.stderr + "\n".join(sb.calls()))


if __name__ == "__main__":
    unittest.main()
