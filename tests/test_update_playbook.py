"""ansible/playbooks/update.yml and its system list.

The list tests always run. The playbook tests need ansible-playbook (the
host has it in /opt/homelab/venv; locally: pip install ansible-core in a
container) and run it for real against a fake `ssh` and `curl`, so nothing
leaves the machine. They are skipped where ansible-playbook is missing.
"""
import json
import os
import pathlib
import re
import shutil
import subprocess
import tempfile
import unittest

from shellstub import ON_WINDOWS, ROOT

SYSTEMS = ROOT / "ansible" / "update-systems.json"
PLAYBOOK = ROOT / "ansible" / "playbooks" / "update.yml"
ORDER = ["learnbox", "recipe-catalog", "homelab-monitoring", "homelab"]

INVENTORY = """\
all:
  hosts:
    learnbox: {ansible_host: "10.0.0.2", proxmox_vmid: 116, guest_node: "eiyan2"}
    cookcatalog: {ansible_host: "10.0.0.2", proxmox_vmid: 115, guest_node: "eiyan2"}
    mon_eiyan: {ansible_host: "10.0.0.1", proxmox_vmid: 201, guest_node: "eiyan"}
    mon_eiyan2: {ansible_host: "10.0.0.2", proxmox_vmid: 200, guest_node: "eiyan2"}
    platform: {ansible_host: "10.0.0.2", proxmox_vmid: 117, guest_node: "eiyan2"}
"""


def systems():
    return json.loads(SYSTEMS.read_text())["update_systems"]


def known_guests():
    names = set()
    for tf in (ROOT / "tofu").glob("*.tf"):
        names.update(re.findall(r"^\s*([a-z0-9_]+)\s*=\s*\{\s*vmid", tf.read_text(), re.M))
    return names | {"platform", "wiki", "wardrobe"}


class SystemListTest(unittest.TestCase):
    def test_order(self):
        self.assertEqual([s["name"] for s in systems()], ORDER)

    def test_command_center_is_not_in_it(self):
        self.assertNotIn("command-center", json.dumps(systems()))

    def test_standby_monitoring_node_first(self):
        mon = next(s for s in systems() if s["name"] == "homelab-monitoring")
        self.assertEqual(mon["guests"], ["mon_eiyan", "mon_eiyan2"])

    def test_every_guest_is_known_to_opentofu(self):
        known = known_guests()
        for s in systems():
            for g in s["guests"]:
                self.assertIn(g, known, f"{s['name']}: {g}")

    def test_every_command_applies_and_snapshots(self):
        for s in systems():
            self.assertIn("--yes", s["command"], s["name"])
            if s["name"] != "homelab":  # its update-lxc.sh always snapshots
                self.assertIn("--snapshot", s["command"], s["name"])


@unittest.skipIf(ON_WINDOWS or not shutil.which("ansible-playbook"), "needs ansible-playbook")
class PlaybookTest(unittest.TestCase):
    def setUp(self):
        self.dir = pathlib.Path(tempfile.mkdtemp(prefix="update-pb-"))
        self.log = self.dir / "calls.log"
        self.log.touch()
        (self.dir / "hosts.yml").write_text(INVENTORY)
        bin_ = self.dir / "bin"
        bin_.mkdir()
        # ssh root@NODE CMD: logs, fails when CMD mentions the FAIL_AT text.
        (bin_ / "ssh").write_text(
            "#!/usr/bin/env bash\n"
            f'echo "ssh $*" >> "{self.log}"\n'
            'if [[ -n "${FAIL_AT:-}" && "$*" == *"$FAIL_AT"* ]]; then\n'
            '  echo "FAIL health: not ready"; echo "  To go back: pct rollback 999 snap"; exit 1\n'
            "fi\n"
            'echo "smoke: 4 ok, 0 failed"\n'
        )
        (bin_ / "curl").write_text(f'#!/usr/bin/env bash\necho "curl $*" >> "{self.log}"\n')
        for f in bin_.iterdir():
            f.chmod(0o755)
        self.bin = bin_

    def play(self, *extra, env=None):
        e = dict(os.environ)
        e["PATH"] = f"{self.bin}:{e['PATH']}"
        e.pop("NTFY_URL", None)
        e.update(env or {})
        return subprocess.run(
            ["ansible-playbook", "-i", str(self.dir / "hosts.yml"), str(PLAYBOOK), *extra],
            capture_output=True, text=True, env=e, timeout=300, cwd=ROOT / "ansible",
        )

    def ssh_calls(self):
        return [l for l in self.log.read_text().splitlines() if l.startswith("ssh ")]

    def test_all_runs_every_system_in_order(self):
        r = self.play()
        self.assertEqual(r.returncode, 0, r.stdout[-3000:])
        calls = self.ssh_calls()
        self.assertEqual(len(calls), 5)
        for want, call in zip(["--ctid 116", "--ctid 115", "--ctid 201", "--ctid 200", "homelab/scripts/update-lxc.sh"], calls):
            self.assertIn(want, call)
        self.assertIn("root@10.0.0.1", calls[2])  # mon_eiyan's node

    def test_one_system(self):
        r = self.play("-e", "only=recipe-catalog")
        self.assertEqual(r.returncode, 0, r.stdout[-3000:])
        self.assertEqual(len(self.ssh_calls()), 1)
        self.assertIn("--ctid 115", self.ssh_calls()[0])

    def test_unknown_system_refused_before_anything(self):
        r = self.play("-e", "only=nope")
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("unknown system nope", r.stdout)
        self.assertEqual(self.ssh_calls(), [])

    def test_stops_at_the_first_failure_and_alerts(self):
        r = self.play(env={"FAIL_AT": "--ctid 201", "NTFY_URL": "http://ntfy.invalid/topic"})
        self.assertNotEqual(r.returncode, 0)
        calls = self.ssh_calls()
        self.assertEqual(len(calls), 3)  # learnbox, recipe-catalog, mon_eiyan - not mon_eiyan2
        self.assertIn("pct rollback 999 snap", r.stdout)
        curl = [l for l in self.log.read_text().splitlines() if l.startswith("curl ")]
        self.assertEqual(len(curl), 1)
        self.assertIn("http://ntfy.invalid/topic", curl[0])
        self.assertIn("homelab-monitoring", curl[0])

    def test_without_ntfy_says_the_alert_was_skipped(self):
        r = self.play(env={"FAIL_AT": "--ctid 116"})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("alert skipped (no NTFY_URL)", r.stdout)
        self.assertEqual(len(self.ssh_calls()), 1)


if __name__ == "__main__":
    unittest.main()
