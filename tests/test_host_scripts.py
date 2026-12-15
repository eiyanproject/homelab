import json
import os
import unittest

from shellstub import ON_WINDOWS, Sandbox

TOKEN = "scripts/runner-token.sh"
ANSIBLE = "scripts/ansible.sh"
RESOURCES = json.dumps([{"vmid": 117, "node": "eiyan2", "type": "lxc"}])
GUESTS = json.dumps({"platform": {"type": "lxc", "node": "eiyan2", "vmid": 117, "ip": "192.168.0.117", "os": "alpine"}})
CLUSTER = json.dumps([{"type": "node", "name": "eiyan2", "ip": "192.168.0.12"}])
LIST_HOSTS = r'''printf '\nplaybook: playbooks/platform.yml\n\n  play #1 (platform): Platform box\tTAGS: []\n    pattern: ['"'"'platform'"'"']\n    hosts (1):\n      platform\n' '''


def secrets(sb, **values):
    path = sb.dir / "secrets.env"
    path.write_text("".join(f"{k}={v}\n" for k, v in values.items()))
    os.chmod(path, 0o600)
    return str(path)


def token_sandbox(read_key=True):
    sb = Sandbox()
    sb.stub("pvesh", f"echo '{RESOURCES}'")
    sb.stub("hostname", "echo eiyan2")
    sb.stub("systemctl", "echo inactive")
    sb.stub("pct")
    sb.stub("curl", """
case "$*" in
  *api/v1/runner/repos*) echo '{"repos": ["eiyanproject/homelab", "eiyanproject/learnbox"]}' ;;
  *registration-token*) echo '{"token": "REGTOKEN"}' ;;
esac""")
    vals = {"GH_RUNNER_PAT": "pat"}
    if read_key:
        vals["PLATFORM_READ_KEY"] = "pk_read"
    return sb, {"HOMELAB_SECRETS": secrets(sb, **vals)}


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class RunnerTokenTest(unittest.TestCase):
    def test_token_needs_read_key(self):
        sb, env = token_sandbox(read_key=False)
        r = sb.run(TOKEN, "--yes", env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("PLATFORM_READ_KEY", r.stderr)
        self.assertFalse(any(c.startswith("curl") for c in sb.calls()))

    def test_token_reads_repos_from_panel(self):
        sb, env = token_sandbox()
        r = sb.run(TOKEN, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        panel = [c for c in calls if "api/v1/runner/repos" in c]
        self.assertEqual(len(panel), 1)
        self.assertIn("Authorization: Bearer pk_read", panel[0])
        self.assertIn("http://192.168.0.117:8080/api/v1/runner/repos", panel[0])
        pushes = [c for c in calls if c.startswith("pct push")]
        self.assertEqual(len(pushes), 2)
        self.assertTrue(pushes[0].endswith("/etc/gh-runner/tokens/eiyanproject__homelab --perms 600"))
        self.assertTrue(pushes[1].endswith("/etc/gh-runner/tokens/eiyanproject__learnbox --perms 600"))


def ansible_sandbox(snapshots=()):
    sb = Sandbox()
    opt = sb.dir / "opt"
    (opt / "venv" / "bin").mkdir(parents=True)
    ap = opt / "venv" / "bin" / "ansible-playbook"
    ap.write_text(
        "#!/usr/bin/env bash\n"
        f'printf "%s\\n" "ansible-playbook $*" >> "{sb.log}"\n'
        f'case "$*" in *--list-hosts*) {LIST_HOSTS} ;; esac\n')
    ap.chmod(0o755)
    sb.stub("tofu", f'[ "$1" = output ] && echo \'{GUESTS}\'; true')
    sb.stub("pvesh", f"echo '{CLUSTER}'")
    sb.stub("hostname", "echo eiyan2")
    listing = "".join(f"\\`-> {s}  2026-12-0{i + 1} 00:00:00  before ansible\\n" for i, s in enumerate(snapshots))
    sb.stub("pct", f'[ "$1" = listsnapshot ] && printf "{listing}current\\n"; true')
    env = {"HOMELAB_OPT": str(opt), "HOMELAB_RUN": str(sb.dir),
           "HOMELAB_SECRETS": secrets(sb, TOFU_STATE_PASSPHRASE="x")}
    return sb, env


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class AnsibleScriptTest(unittest.TestCase):
    def test_ansible_yes_snapshots_first(self):
        sb, env = ansible_sandbox()
        r = sb.run(ANSIBLE, "platform", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        snap = next(i for i, c in enumerate(calls) if c.startswith("pct snapshot 117 pre-ansible-"))
        run = next(i for i, c in enumerate(calls) if c.startswith("ansible-playbook") and "--list-hosts" not in c)
        self.assertLess(snap, run)
        self.assertNotIn("--check", calls[run])
        self.assertIn("pct rollback 117 pre-ansible-", r.stdout)

    def test_ansible_check_mode_no_snapshot(self):
        sb, env = ansible_sandbox()
        r = sb.run(ANSIBLE, "platform", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        self.assertFalse(any(c.startswith("pct") for c in calls))
        self.assertTrue(any("--check" in c for c in calls if c.startswith("ansible-playbook")))

    def test_update_playbook_takes_no_snapshot_of_its_own(self):
        # Each system's update-lxc.sh snapshots its container itself.
        sb, env = ansible_sandbox()
        r = sb.run(ANSIBLE, "update", "--yes", "-e", "only=learnbox", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        self.assertFalse(any(c.startswith("pct snapshot") for c in calls), calls)
        self.assertFalse(any("--list-hosts" in c for c in calls), calls)
        run = [c for c in calls if c.startswith("ansible-playbook")]
        self.assertEqual(len(run), 1)
        self.assertIn("playbooks/update.yml", run[0])
        self.assertIn("-e only=learnbox", run[0])

    def test_ansible_keeps_three_snapshots(self):
        old = [f"pre-ansible-2026120{d}T000000Z" for d in range(1, 6)]
        sb, env = ansible_sandbox(snapshots=old)
        r = sb.run(ANSIBLE, "platform", "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        deleted = [c for c in sb.calls() if c.startswith("pct delsnapshot")]
        self.assertEqual(deleted, [f"pct delsnapshot 117 {old[0]}", f"pct delsnapshot 117 {old[1]}"])


if __name__ == "__main__":
    unittest.main()
