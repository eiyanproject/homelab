"""scripts/create-lxc.sh and scripts/update-lxc.sh, against stand-ins for
Proxmox, the CT and the step scripts they run. State lives in flag files in the
sandbox, so a stand-in pct create "makes" the CT and pvesh sees it."""
import os
import shutil
import subprocess
import unittest

from shellstub import ON_WINDOWS, ROOT, Sandbox

CREATE = "scripts/create-lxc.sh"
UPDATE = "scripts/update-lxc.sh"
KEY = "pk_" + "A" * 43


def sandbox(push=True, tools=True, pat=True, ct=False, unpriv=False, installed=False,
            owner=False, read_key=False, timer=False, ready=True, features="mount=cifs,nesting=1",
            smoke_ok=True):
    sb = Sandbox()
    st = sb.dir / "state"
    st.mkdir()
    for name, on in (("ct", ct), ("fw", ct), ("unpriv", unpriv), ("installed", installed),
                     ("owner", owner), ("key", read_key), ("timer", timer), ("ready", ready),
                     ("smokefail", not smoke_ok)):
        if on:
            (st / name).touch()

    # The step scripts: log, then change the state as the real one would.
    steps = sb.dir / "steps"
    steps.mkdir()
    actions = {
        "setup-host.sh": "",
        "tofu.sh": "",
        "ansible.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/installed"',
        "runner-token.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/timer"',
        "smoke.sh": f'if [ -e "{st}/smokefail" ]; then echo "FAIL parts: glitchtip is not up"; exit 1; fi',
    }
    for name, act in actions.items():
        p = steps / name
        p.write_text(f'#!/usr/bin/env bash\nprintf "%s\\n" "step {name} $*" >> "{sb.log}"\n{act}\ntrue\n')
        p.chmod(0o755)

    sb.stub("hostname", "echo eiyan2")
    sb.stub("git", "true" if push else 'case "$*" in *"push --dry-run"*) exit 1 ;; esac')
    sb.stub("ssh-keygen", 'f=""; while [ $# -gt 0 ]; do [ "$1" = -f ] && f=$2; shift; done; echo key > "$f"; echo "ssh-ed25519 PUB" > "$f.pub"')
    sb.stub("tofu")
    sb.stub("pvesh", f"""
case "$2" in
  /cluster/resources)
    if [ -e "{st}/ct" ]; then echo '[{{"vmid": 117, "node": "eiyan2", "type": "lxc"}}]'; else echo '[]'; fi ;;
  /nodes/eiyan2/lxc/117/config)
    if [ -e "{st}/unpriv" ]; then echo '{{"unprivileged": 1, "features": "nesting=1"}}'; else echo '{{"features": "{features}"}}'; fi ;;
  /nodes/eiyan2/storage/local-lvm/status) echo '{{"avail": 53687091200}}' ;;
  /nodes/eiyan2/lxc/117/firewall/rules)
    if [ -e "{st}/fw" ]; then echo '[{{"dport": "8080"}}, {{"dport": "8000"}}]'; else echo '[]'; fi ;;
esac""")
    sb.stub("pct", f"""
case "$*" in
  "create 117 "*) touch "{st}/ct" ;;
  "status 117") if [ -e "{st}/ct" ]; then echo "status: running"; fi ;;
  *"wget -q"*) [ ! -e "{st}/nonet" ] ;;
  "destroy 117"*) rm -f "{st}/ct" "{st}/unpriv" "{st}/installed" "{st}/owner" "{st}/key" ;;
  *"test -x"*) [ -e "{st}/installed" ] ;;
  *"SELECT count(*) FROM api_keys"*) if [ -e "{st}/key" ]; then echo 1; else echo 0; fi ;;
  *"SELECT count(*) FROM owner"*) if [ -e "{st}/owner" ]; then echo 1; else echo 0; fi ;;
  *"DELETE FROM api_keys"*) true ;;
  *"platform-panel adduser"*) read -r pw; [ ${{#pw}} -ge 12 ] && touch "{st}/owner" && echo "TOTPSECRET" ;;
  *"platform-panel addkey"*) touch "{st}/key"; printf 'Key "host-timer" (shown once; it is stored hashed):\\n{KEY}\\n' ;;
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
    pve = sb.dir / "pve" / "nodes" / "eiyan2" / "lxc"
    pve.mkdir(parents=True)
    (pve / "117.conf").write_text("arch: amd64\nfeatures: nesting=1,mount=cifs\nparent: snap\n\n[snap]\narch: amd64\n")
    env = {"HOMELAB_PVE_DIR": str(sb.dir / "pve"), "HOMELAB_STEPS": str(steps), "HOMELAB_OPT": str(opt), "HOMELAB_SECRETS": str(sec),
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
                f.write('gateway = "192.168.0.1"\nalpine_template = "local:vztmpl/alpine.tar.xz"\n')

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

    def test_plan_shows_the_free_space(self):
        sb, env, st = sandbox()
        r = sb.run(CREATE, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), [])
        self.assertIn("50 GB free", r.stdout)
        self.assertFalse(any(c.startswith("pct create") for c in sb.calls()))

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
        self.assertEqual(steps(sb), ["ansible.sh platform --yes", "runner-token.sh --install-timer --yes"])
        calls = sb.calls()
        create = next(c for c in calls if c.startswith("pct create 117"))
        for part in ("pct create 117 local:vztmpl/alpine", "--unprivileged 0", "--features nesting=1,mount=cifs",
                     "--rootfs local-lvm:16", "ip=192.168.0.117/24,gw=192.168.0.1", "--onboot 1"):
            self.assertIn(part, create)
        self.assertIn("pvesh set /nodes/eiyan2/lxc/117/firewall/options --enable 1 --policy_in DROP", "\n".join(calls))
        self.assertEqual(sum("firewall/rules --type in" in c for c in calls), 2)
        self.assertIn(f"PLATFORM_READ_KEY={KEY}", (sb.dir / "secrets.env").read_text())
        self.assertNotIn(KEY, r.stdout + r.stderr)
        delete = next(i for i, c in enumerate(calls) if "DELETE FROM api_keys" in c)
        addkey = next(i for i, c in enumerate(calls) if "platform-panel addkey" in c)
        self.assertLess(delete, addkey)
        self.assertIn("Settings -> Unlock changes -> Storage", r.stdout)

    def test_done_box_only_reruns_the_role(self):
        sb, env, _ = sandbox(ct=True, installed=True, owner=True, read_key=True, timer=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh platform --yes"])
        self.assertFalse(any("addkey" in c or "adduser" in c or "pct set" in c for c in sb.calls()))

    def test_saved_key_missing_from_the_panel_is_made_again(self):
        sb, env, st = sandbox(ct=True, installed=True, owner=True, read_key=True, timer=True)
        (st / "key").unlink()
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(any("platform-panel addkey" in c for c in sb.calls()))

    def test_no_network_shows_what_the_ct_has(self):
        sb, env, st = sandbox(owner=True)
        (st / "nonet").touch()
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("can't reach dl-cdn.alpinelinux.org", r.stdout)
        self.assertIn("has no network", r.stderr)
        self.assertEqual(steps(sb), [])

    def test_rerun_after_a_half_made_ct_adds_the_firewall(self):
        sb, env, st = sandbox(ct=True, owner=True)
        (st / "fw").unlink()
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(sum("firewall/rules --type in" in c for c in sb.calls()), 2)

    def test_caps_let_docker_start_and_restart_once(self):
        sb, env, _ = sandbox(ct=True, installed=True, owner=True, read_key=True, timer=True)
        conf = sb.dir / "pve" / "nodes" / "eiyan2" / "lxc" / "117.conf"
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        main, snap = conf.read_text().split("[snap]")
        self.assertIn("lxc.cap.drop:\nlxc.cap.drop: ipc_owner mac_admin", main)
        for kept in ("mknod", "audit_write"):
            self.assertNotIn(kept, main)
        self.assertIn("sys_module", main)
        self.assertNotIn("lxc.cap", snap)
        self.assertIn("pct reboot 117", sb.calls())
        again = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertEqual(sb.calls().count("pct reboot 117"), 1)

    def test_dropped_features_are_set_again(self):
        sb, env, _ = sandbox(ct=True, installed=True, owner=True, read_key=True, timer=True, features="nesting=1")
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("pct set 117 --features nesting=1,mount=cifs", sb.calls())

    def test_unprivileged_ct_needs_recreate(self):
        sb, env, st = sandbox(ct=True, unpriv=True, installed=True, owner=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("--recreate --yes", r.stdout)
        self.assertFalse(any(c.startswith(("pct destroy", "pct stop", "pct create")) for c in sb.calls()))
        self.assertEqual(steps(sb), [])
        plan = sb.run(CREATE, env=env)
        self.assertEqual(plan.returncode, 0, plan.stderr)
        self.assertIn("DESTROYS", plan.stdout)

    def test_recreate_destroys_forgets_and_makes_it_privileged(self):
        sb, env, st = sandbox(ct=True, unpriv=True, installed=True, owner=True, read_key=True, timer=True)
        (st / "owner").unlink()   # a fresh box asks for the login; give it a key stand-in instead
        r = sb.run(CREATE, "--recreate", "--yes", env=env)
        calls = sb.calls()
        destroy = calls.index("pct destroy 117 --purge 1")
        create = next(i for i, c in enumerate(calls) if c.startswith("pct create 117"))
        self.assertLess(destroy, create)
        self.assertIn('tofu.sh --forget module.guest["platform"] --yes', steps(sb))
        # the old key went with the old box, so a new one is made (after the login step)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script in a terminal", r.stderr)

    def test_login_without_a_terminal_stops_with_a_reason(self):
        sb, env, _ = sandbox(ct=True, installed=True)
        r = sb.run(CREATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script in a terminal", r.stderr)
        self.assertFalse(any("adduser" in c for c in sb.calls()))

    def test_panel_not_answering_says_run_again(self):
        sb, env, _ = sandbox(ct=True, ready=False)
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
        self.assertEqual(steps(sb), ["ansible.sh platform --yes", "smoke.sh http://192.168.0.117:8080"])
        self.assertIn("is up", r.stdout)

    def test_update_failed_check_points_at_rollback(self):
        sb, env, _ = sandbox(ct=True, smoke_ok=False)
        r = sb.run(UPDATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("FAIL parts", r.stdout)
        self.assertIn("after-update check failed", r.stderr)
        self.assertIn("pct rollback", r.stderr)

    def test_update_refuses_the_unprivileged_ct(self):
        sb, env, _ = sandbox(ct=True, unpriv=True)
        r = sb.run(UPDATE, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("--recreate", r.stderr)
        self.assertEqual(steps(sb), [])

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
