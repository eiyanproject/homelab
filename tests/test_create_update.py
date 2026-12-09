"""scripts/create-lxc.sh and scripts/update-lxc.sh, against stand-ins for
Proxmox, the CT and the step scripts they run. State lives in flag files in the
sandbox, so a stand-in tofu.sh "creates" the CT and pct sees it."""
import os
import shutil
import subprocess
import unittest

from shellstub import ON_WINDOWS, ROOT, Sandbox

CREATE = "scripts/create-lxc.sh"
UPDATE = "scripts/update-lxc.sh"
KEY = "pk_" + "A" * 43


def sandbox(push=True, tools=True, omv=True, pat=True, ct=False, mounted=False, installed=False,
            owner=False, read_key=False, timer=False, ready=True):
    sb = Sandbox()
    st = sb.dir / "state"
    st.mkdir()
    for name, on in (("ct", ct), ("mounted", mounted), ("installed", installed),
                     ("owner", owner), ("timer", timer), ("ready", ready)):
        if on:
            (st / name).touch()

    # The step scripts: log, then change the state as the real one would.
    steps = sb.dir / "steps"
    steps.mkdir()
    actions = {
        "setup-host.sh": "",
        "tofu.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/ct"',
        "platform-mount.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/mounted"',
        "ansible.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/installed"',
        "runner-token.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/timer"',
    }
    for name, act in actions.items():
        p = steps / name
        p.write_text(f'#!/usr/bin/env bash\nprintf "%s\\n" "step {name} $*" >> "{sb.log}"\n{act}\ntrue\n')
        p.chmod(0o755)

    sb.stub("hostname", "echo eiyan2")
    sb.stub("git", "true" if push else 'case "$*" in *"push --dry-run"*) exit 1 ;; esac')
    sb.stub("ssh-keygen", 'f=""; while [ $# -gt 0 ]; do [ "$1" = -f ] && f=$2; shift; done; echo key > "$f"; echo "ssh-ed25519 PUB" > "$f.pub"')
    sb.stub("tofu")
    status = "omv-homelab nfs active 100 10 90 10%" if omv else "local dir active 1 1 1 1%"
    sb.stub("pvesm", f'echo "Name Type Status Total Used Available %"; echo "{status}"')
    sb.stub("pvesh", f"""
case "$2" in
  /cluster/resources)
    if [ -e "{st}/ct" ]; then echo '[{{"vmid": 117, "node": "eiyan2", "type": "lxc"}}]'; else echo '[]'; fi ;;
  /nodes/eiyan2/lxc/117/config)
    if [ -e "{st}/mounted" ]; then echo '{{"mp0": "/mnt/pve/omv-homelab/platform,mp=/mnt/omv"}}'; else echo '{{}}'; fi ;;
  /nodes/eiyan2/storage/local-lvm/status) echo '{{"avail": 53687091200}}' ;;
esac""")
    sb.stub("pct", f"""
case "$*" in
  *"test -x"*) [ -e "{st}/installed" ] ;;
  *"SELECT count(*) FROM owner"*) if [ -e "{st}/owner" ]; then echo 1; else echo 0; fi ;;
  *"DELETE FROM api_keys"*) true ;;
  *"platform-panel adduser"*) read -r pw; [ ${{#pw}} -ge 12 ] && touch "{st}/owner" && echo "TOTPSECRET" ;;
  *"platform-panel addkey"*) printf 'Key "host-timer" (shown once; it is stored hashed):\\n{KEY}\\n' ;;
  *) true ;;
esac""")
    sb.stub("systemctl", f'[ -e "{st}/timer" ]')
    sb.stub("curl", f'[ -e "{st}/ready" ] && case "$*" in *metrics*) echo \'platform_build_info{{version="0.1.0",commit="abc1234"}} 1\' ;; esac')

    opt = sb.dir / "opt"
    if tools:
        (opt / "venv" / "bin").mkdir(parents=True)
        (opt / "venv" / "bin" / "ansible-playbook").write_text("#!/bin/sh\n")
        (opt / "venv" / "bin" / "ansible-playbook").chmod(0o755)
    vals = {}
    if tools:
        vals.update(PVE_API_TOKEN="t", TOFU_STATE_PASSPHRASE="p")
    if pat:
        vals["GH_RUNNER_PAT"] = "ghpat"
    if read_key:
        vals["PLATFORM_READ_KEY"] = KEY
    sec = sb.dir / "secrets.env"
    sec.write_text("".join(f"{k}={v}\n" for k, v in vals.items()))
    os.chmod(sec, 0o600)
    env = {"HOMELAB_STEPS": str(steps), "HOMELAB_OPT": str(opt), "HOMELAB_SECRETS": str(sec),
           "HOMELAB_WAIT_STEP": "0", "HOME": str(sb.dir / "home")}
    return sb, env, st


def steps(sb):
    return [c[len("step "):] for c in sb.calls() if c.startswith("step ")]


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class CreateTest(unittest.TestCase):
    def setUp(self):
        # The real tofu/site.auto.tfvars is not in git; the tools check needs one.
        self.tfvars = os.path.join(os.path.dirname(__file__), "..", "tofu", "site.auto.tfvars")
        self.made = not os.path.exists(self.tfvars)
        if self.made:
            with open(self.tfvars, "w") as f:
                f.write('alpine_template = "local:vztmpl/alpine.tar.xz"\n')

    def tearDown(self):
        if self.made:
            os.remove(self.tfvars)

    def test_plan_changes_nothing(self):
        sb, env, st = sandbox(tools=False, pat=False)
        r = sb.run(CREATE, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("TO DO", r.stdout)
        self.assertIn("plan only", r.stdout)
        self.assertEqual(steps(sb), ["setup-host.sh "])
        self.assertFalse((st / "ct").exists())

    def test_plan_shows_the_tofu_plan_for_this_guest_only(self):
        sb, env, _ = sandbox()
        r = sb.run(CREATE, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ['tofu.sh --target module.guest["platform"]'])
        self.assertIn("50 GB free", r.stdout)

    def test_refuses_an_inactive_omv_storage(self):
        sb, env, _ = sandbox(omv=False)
        r = sb.run(CREATE, "--omv-storage", "omv-homelab", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("omv-homelab is not active", r.stderr)
        self.assertEqual(steps(sb), [])

    def test_omv_storage_binds_the_share(self):
        sb, env, _ = sandbox(owner=True)
        r = sb.run(CREATE, "--omv-storage", "omv-homelab", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("platform-mount.sh --storage omv-homelab --yes", steps(sb))

    def test_no_push_access_and_no_terminal_stops_before_the_ct(self):
        sb, env, _ = sandbox(push=False)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("ssh-ed25519 PUB", r.stdout)
        self.assertIn("settings/keys", r.stdout)
        self.assertIn("deploy key", r.stderr)
        self.assertEqual(steps(sb), [])
        self.assertIn("Host github-homelab", (sb.dir / "home" / ".ssh" / "config").read_text())
        self.assertIn("remote set-url --push origin github-homelab:eiyanproject/homelab.git", "\n".join(sb.calls()))

    def test_full_install_in_order_and_key_never_shown(self):
        sb, env, st = sandbox(owner=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("later", r.stdout)
        self.assertEqual(steps(sb), [
            'tofu.sh --target module.guest["platform"] --yes',
            "ansible.sh platform --yes",
            "runner-token.sh --install-timer --yes",
        ])
        self.assertIn(f"PLATFORM_READ_KEY={KEY}", (sb.dir / "secrets.env").read_text())
        self.assertNotIn(KEY, r.stdout + r.stderr)
        calls = sb.calls()
        delete = next(i for i, c in enumerate(calls) if "DELETE FROM api_keys" in c)
        addkey = next(i for i, c in enumerate(calls) if "platform-panel addkey" in c)
        self.assertLess(delete, addkey)

    def test_done_box_only_reruns_the_role(self):
        sb, env, _ = sandbox(ct=True, mounted=True, installed=True, owner=True, read_key=True, timer=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh platform --yes"])
        self.assertFalse(any("addkey" in c or "adduser" in c for c in sb.calls()))

    def test_login_without_a_terminal_stops_with_a_reason(self):
        sb, env, _ = sandbox(ct=True, mounted=True, installed=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script in a terminal", r.stderr)
        self.assertFalse(any("adduser" in c for c in sb.calls()))

    def test_panel_not_answering_says_run_again(self):
        sb, env, _ = sandbox(ct=True, mounted=True, ready=False)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script again", r.stderr)


@unittest.skipIf(ON_WINDOWS or not shutil.which("git"), "needs bash and git; CI runs it on Linux")
class StandaloneTest(unittest.TestCase):
    """A copy fetched with curl, alone in a folder, makes the checkout and runs from it."""

    def test_lone_download_makes_the_checkout(self):
        sb, env, _ = sandbox(tools=False, pat=False)
        (sb.bin / "git").unlink()          # the real git here
        remote = sb.dir / "remote"
        shutil.copytree(ROOT, remote, ignore=shutil.ignore_patterns(".git", ".terraform", "__pycache__"))
        g = ["git", "-c", "user.name=t", "-c", "user.email=t@t.invalid", "-C", str(remote)]
        for cmd in (["init", "-q", "-b", "main"], ["add", "-A"], ["commit", "-q", "-m", "x"]):
            subprocess.run(g + cmd, check=True)
        dl = sb.dir / "download"
        dl.mkdir()
        shutil.copy(ROOT / CREATE, dl / "create-lxc.sh")
        checkout = sb.dir / "checkout"
        full = dict(os.environ, PATH=f"{sb.bin}:{os.environ['PATH']}",
                    HOMELAB_REPO=str(remote), HOMELAB_DIR=str(checkout), **env)
        r = subprocess.run(["bash", str(dl / "create-lxc.sh")], capture_output=True, text=True, env=full, timeout=60)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(f"making {checkout} a checkout", r.stdout)
        self.assertTrue((checkout / "scripts" / "lib.sh").is_file())
        self.assertIn("plan only", r.stdout)


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class UpdateTest(unittest.TestCase):
    def test_update_plan_is_check_mode(self):
        sb, env, _ = sandbox(ct=True)
        r = sb.run(UPDATE, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh platform"])
        self.assertIn("abc1234", r.stdout)

    def test_update_applies_and_waits_for_ready(self):
        sb, env, _ = sandbox(ct=True)
        r = sb.run(UPDATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh platform --yes"])
        self.assertIn("is up", r.stdout)

    def test_update_not_ready_points_at_rollback(self):
        sb, env, _ = sandbox(ct=True, ready=False)
        r = sb.run(UPDATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("pct rollback", r.stderr)

    def test_update_without_the_ct(self):
        sb, env, _ = sandbox()
        r = sb.run(UPDATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("create-lxc.sh", r.stderr)
        self.assertEqual(steps(sb), [])


if __name__ == "__main__":
    unittest.main()
