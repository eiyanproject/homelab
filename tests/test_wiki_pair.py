"""scripts/wiki-pair.sh against a stand-in hub (curl) and wiki box (pct):
adds each side once, shares only the folders not yet shared, never puts
the hub's API key on a command line."""
import json
import os
import unittest

from shellstub import ON_WINDOWS, Sandbox

PAIR = "scripts/wiki-pair.sh"
WIKI = "WIKIWIK-AAAAAAA"
HUB = "HUBHUBH-BBBBBBB"


def sandbox(hub_knows=False, wiki_knows=False, shared=("a",), key=True):
    sb = Sandbox()
    folders = [{"id": f, "label": f.upper(), "devices": [{"deviceID": HUB}] + ([{"deviceID": WIKI}] if f in shared else [])}
               for f in ("a", "b c")]
    devices = [{"deviceID": HUB}] + ([{"deviceID": WIKI}] if hub_knows else [])
    data = sb.dir / "data"
    data.mkdir()
    (data / "folders").write_text(json.dumps(folders))
    (data / "devices").write_text(json.dumps(devices))
    sb.stub("pvesh", 'echo \'[{"vmid": 118, "node": "eiyan", "type": "lxc"}]\'')
    sb.stub("hostname", "echo eiyan")
    sb.stub("systemctl", '[[ $1 != is-active ]]')
    sb.stub("pct", f"""
case "$*" in
  *"show system"*) echo '{{"myID": "{WIKI}"}}' ;;
  *"config devices list"*) echo "{WIKI}"; {"echo " + HUB if wiki_knows else "true"} ;;
esac""")
    # Records the header file's content, so a test can check the key went there.
    sb.stub("curl", f"""
for a in "$@"; do case "$a" in @/dev/fd/*|@/proc/*) cat "${{a#@}}" >> "{sb.dir}/headers" ;; esac; done
case "${{@: -1}}" in
  http://hub/rest/system/status) echo '{{"myID": "{HUB}"}}' ;;
  http://hub/rest/config/devices) cat "{data}/devices" ;;
  http://hub/rest/config/folders) cat "{data}/folders" ;;
  http://hub/rest/config/defaults/device) echo '{{"deviceID": "", "compression": "metadata"}}' ;;
  *) echo '{{}}' ;;
esac""")
    sec = sb.dir / "secrets.env"
    sec.write_text("HUB_SYNCTHING_API_KEY=sekrit\n" if key else "")
    os.chmod(sec, 0o600)
    env = {"HOMELAB_SECRETS": str(sec), "HUB_SYNCTHING_URL": "http://hub"}
    return sb, env


def writes(sb):
    return [c for c in sb.calls() if c.startswith("curl") and " -X GET " not in c]


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class WikiPairTest(unittest.TestCase):
    def test_plan_changes_nothing(self):
        sb, env = sandbox()
        r = sb.run(PAIR, env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('TO ADD (as "wiki"', r.stdout)
        self.assertIn("to share    b c", r.stdout)
        self.assertIn("plan only", r.stdout)
        self.assertEqual(writes(sb), [])
        self.assertFalse(any("devices add" in c for c in sb.calls()))

    def test_yes_pairs_both_sides_and_shares_the_rest(self):
        sb, env = sandbox()
        r = sb.run(PAIR, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        add = next(c for c in calls if "config devices add" in c)
        for part in (f"--device-id {HUB}", "--name hub", "--addresses tcp://192.168.0.36:22000", "--auto-accept-folders"):
            self.assertIn(part, add)
        w = writes(sb)
        self.assertEqual(len(w), 2, w)
        self.assertIn("-X POST", w[0])
        self.assertIn("http://hub/rest/config/devices", w[0])
        self.assertIn('"name": "wiki"', w[0])
        self.assertIn('"compression": "metadata"', w[0])     # from the hub's defaults
        self.assertIn("-X PATCH", w[1])
        self.assertIn("http://hub/rest/config/folders/b%20c", w[1])
        self.assertIn(f'"deviceID": "{HUB}"}}, {{"deviceID": "{WIKI}"', w[1])  # keeps the hub's own entry
        self.assertIn("shared folder b c", r.stdout)

    def test_nothing_to_do_writes_nothing(self):
        sb, env = sandbox(hub_knows=True, wiki_knows=True, shared=("a", "b c"))
        r = sb.run(PAIR, "--yes", "--quiet", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(r.stdout, "")
        self.assertEqual(writes(sb), [])

    def test_key_only_in_a_header_file(self):
        sb, env = sandbox()
        sb.run(PAIR, "--yes", env=env)
        self.assertFalse(any("sekrit" in c for c in sb.calls()))
        self.assertIn("X-API-Key: sekrit", (sb.dir / "headers").read_text())

    def test_without_the_key(self):
        sb, env = sandbox(key=False)
        r = sb.run(PAIR, env=env)
        self.assertEqual(r.returncode, 1)
        self.assertIn("HUB_SYNCTHING_API_KEY missing", r.stderr)

    def test_timer(self):
        sb, env = sandbox(hub_knows=True, wiki_knows=True, shared=("a", "b c"))
        units = sb.dir / "units"
        units.mkdir()
        r = sb.run(PAIR, "--yes", "--install-timer", env=dict(env, HOMELAB_UNIT_DIR=str(units)))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("OnUnitActiveSec=15min", (units / "homelab-wiki-pair.timer").read_text())
        self.assertIn("wiki-pair.sh --yes --quiet", (units / "homelab-wiki-pair.service").read_text())
        self.assertIn("systemctl enable --now homelab-wiki-pair.timer", sb.calls())
