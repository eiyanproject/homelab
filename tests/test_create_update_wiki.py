"""scripts/create-lxc.sh wiki and scripts/update-lxc.sh wiki (create-wiki.sh,
update-wiki.sh), against stand-ins for Proxmox, the CT and the step scripts.
State lives in flag files, so a stand-in pct create "makes" CT 118."""
import os
import unittest

from shellstub import ON_WINDOWS, Sandbox

CREATE = "scripts/create-lxc.sh"
UPDATE = "scripts/update-lxc.sh"


def sandbox(push=True, tools=True, ct=False, installed=False, key=False, ready=True, paired=False, hub_key=True):
    sb = Sandbox()
    st = sb.dir / "state"
    st.mkdir()
    for name, on in (("ct", ct), ("installed", installed), ("key", key), ("ready", ready), ("paired", paired)):
        if on:
            (st / name).touch()
    steps = sb.dir / "steps"
    steps.mkdir()
    actions = {
        "setup-host.sh": "",
        "tofu.sh": "",
        "ansible.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/installed"',
        "wiki-pair.sh": f'[[ " $* " == *" --yes "* ]] && touch "{st}/paired"',
    }
    for name, act in actions.items():
        p = steps / name
        p.write_text(f'#!/usr/bin/env bash\nprintf "%s\\n" "step {name} $*" >> "{sb.log}"\n{act}\ntrue\n')
        p.chmod(0o755)
    sb.stub("hostname", "echo eiyan")
    sb.stub("git", "true" if push else 'case "$*" in *"push --dry-run"*) exit 1 ;; esac')
    sb.stub("tofu")
    sb.stub("systemctl", f'[[ "$*" == "is-enabled homelab-wiki-pair.timer" && -e "{st}/paired" ]]')
    sb.stub("pvesh", f"""
case "$2" in
  /cluster/resources)
    if [ -e "{st}/ct" ]; then echo '[{{"vmid": 118, "node": "eiyan", "type": "lxc"}}]'; else echo '[]'; fi ;;
  /nodes/eiyan/storage/local-lvm/status) echo '{{"avail": 53687091200}}' ;;
  /nodes/eiyan/lxc/118/config) echo '{{"features": "keyctl=1,nesting=1"}}' ;;
  */firewall/rules) if [ "$1" = get ]; then echo '[]'; fi ;;
esac""")
    sb.stub("pct", f"""
case "$*" in
  "status 118") echo "status: running" ;;
  "create 118 "*) touch "{st}/ct" ;;
  *"wget -q"*) true ;;
  *"test -x /usr/local/bin/wiki-sync"*) [ -e "{st}/installed" ] ;;
  *"test -s /etc/wiki-sync/api-key"*) [ -e "{st}/key" ] ;;
  *) true ;;
esac""")
    sb.stub("curl", f'[ -e "{st}/ready" ] && case "$*" in *metrics*) echo \'wiki_sync_build_info{{version="0.1.0",commit="def5678"}} 1\' ;; *readyz*) echo \'{{"status":"fail"}}\' ;; esac')
    opt = sb.dir / "opt"
    if tools:
        (opt / "venv" / "bin").mkdir(parents=True)
        (opt / "venv" / "bin" / "ansible-playbook").write_text("#!/bin/sh\n")
        (opt / "venv" / "bin" / "ansible-playbook").chmod(0o755)
    sec = sb.dir / "secrets.env"
    sec.write_text(("PVE_API_TOKEN=t\nTOFU_STATE_PASSPHRASE=p\n" if tools else "")
                   + ("HUB_SYNCTHING_API_KEY=h\n" if hub_key else ""))
    os.chmod(sec, 0o600)
    env = {"HOMELAB_STEPS": str(steps), "HOMELAB_OPT": str(opt), "HOMELAB_SECRETS": str(sec),
           "HOMELAB_WAIT_STEP": "0", "HOME": str(sb.dir / "home")}
    return sb, env, st


def steps(sb):
    return [c[len("step "):] for c in sb.calls() if c.startswith("step ")]


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class CreateWikiTest(unittest.TestCase):
    def setUp(self):
        self.tfvars = os.path.join(os.path.dirname(__file__), "..", "tofu", "site.auto.tfvars")
        self.made = not os.path.exists(self.tfvars)
        if self.made:
            with open(self.tfvars, "w") as f:
                f.write('gateway = "192.168.0.1"\nalpine_template = "local:vztmpl/alpine.tar.xz"\n')

    def tearDown(self):
        if self.made:
            os.remove(self.tfvars)

    def test_plan_changes_nothing(self):
        sb, env, st = sandbox()
        r = sb.run(CREATE, "wiki", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("wiki box: CT 118", r.stdout)
        self.assertIn("TO DO", r.stdout)
        self.assertIn("plan only", r.stdout)
        self.assertEqual(steps(sb), [])
        self.assertFalse((st / "ct").exists())

    def test_yes_makes_and_installs(self):
        sb, env, st = sandbox()
        r = sb.run(CREATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ['tofu.sh --forget module.guest["wiki"] --yes',
                                     "tofu.sh -refresh-only --yes", "ansible.sh wiki --yes",
                                     "wiki-pair.sh --install-timer --yes"])
        calls = sb.calls()
        create = next(c for c in calls if c.startswith("pct create 118"))
        for part in ("pct create 118 local:vztmpl/alpine", "--unprivileged 1", "--features nesting=1,keyctl=1",
                     "--rootfs local-lvm:6", "--memory 1536", "ip=192.168.0.118/24,gw=192.168.0.1"):
            self.assertIn(part, create)
        joined = "\n".join(calls)
        for port in ("3000", "8090", "8384", "22000"):
            self.assertIn(f"--dport {port}", joined)
        self.assertIn("pvesh set /nodes/eiyan/lxc/118/firewall/options --enable 1 --policy_in DROP", joined)
        self.assertIn("the wiki box is up", r.stdout)
        self.assertIn("wiki-sync devkey", r.stdout)

    def test_rerun_only_installs(self):
        sb, env, _ = sandbox(ct=True, installed=True, key=True, paired=True)
        r = sb.run(CREATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["tofu.sh -refresh-only --yes", "ansible.sh wiki --yes"])
        self.assertFalse(any(c.startswith(("pct create", "pct set")) for c in sb.calls()))
        r = sb.run(CREATE, "wiki", env=env)
        self.assertNotIn("TO DO", r.stdout)

    def test_pairing_waits_for_the_hub_key(self):
        sb, env, st = sandbox(ct=True, installed=True, hub_key=False)
        r = sb.run(CREATE, "wiki", env=env)
        self.assertIn("asks for CT 107's Syncthing API key", r.stdout)
        r = sb.run(CREATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("HUB_SYNCTHING_API_KEY is missing", r.stderr)
        self.assertNotIn("wiki-pair.sh --install-timer --yes", steps(sb))

    def test_not_ready_says_run_again(self):
        sb, env, _ = sandbox(ready=False)
        r = sb.run(CREATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("run this script again", r.stderr)

    def test_platform_is_still_the_default(self):
        sb, env, _ = sandbox()
        r = sb.run(CREATE, "--help", env=env)
        self.assertIn("platform box", r.stdout)


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class UpdateWikiTest(unittest.TestCase):
    def test_plan_is_check_mode(self):
        sb, env, _ = sandbox(ct=True, installed=True)
        r = sb.run(UPDATE, "wiki", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh wiki"])
        self.assertIn("def5678", r.stdout)

    def test_yes_applies_and_shows_readiness(self):
        sb, env, _ = sandbox(ct=True, installed=True)
        r = sb.run(UPDATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(steps(sb), ["ansible.sh wiki --yes"])
        self.assertIn("readiness:", r.stdout)

    def test_down_points_at_rollback(self):
        sb, env, _ = sandbox(ct=True, ready=False)
        r = sb.run(UPDATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("pct rollback", r.stderr)

    def test_without_the_ct(self):
        sb, env, _ = sandbox()
        r = sb.run(UPDATE, "wiki", "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("create-lxc.sh wiki", r.stderr)


if __name__ == "__main__":
    unittest.main()
