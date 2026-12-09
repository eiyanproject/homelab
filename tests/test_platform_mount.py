import json
import unittest

from shellstub import ON_WINDOWS, Sandbox

SCRIPT = "scripts/platform-mount.sh"
RESOURCES = json.dumps([{"vmid": 117, "node": "eiyan2", "type": "lxc"}])


def sandbox(mp0: str = "", storage_active: bool = True, kind: str = "nfs", writable: bool = True) -> Sandbox:
    sb = Sandbox()
    status = f"omv-homelab {kind} active 100 10 90 10%" if storage_active else "local dir active 1 1 1 1%"
    sb.stub("setpriv", "true" if writable else "false")
    sb.stub("pvesm", f'echo "Name Type Status Total Used Available %"; echo "{status}"')
    config = json.dumps({"hostname": "platform", **({"mp0": mp0} if mp0 else {})})
    sb.stub("pvesh", f"""
case "$1 $2" in
  "get /cluster/resources") echo '{RESOURCES}' ;;
  "get /nodes/eiyan2/lxc/117/config") echo '{config}' ;;
esac""")
    sb.stub("chown")
    return sb


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class PlatformMountTest(unittest.TestCase):
    def env(self, sb):
        return {"HOMELAB_PVE_MNT": str(sb.dir / "mnt")}

    def test_plan_only_changes_nothing(self):
        sb = sandbox()
        r = sb.run(SCRIPT, env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(f"pct set 117 -mp0 {sb.dir}/mnt/omv-homelab/platform,mp=/mnt/omv", r.stdout)
        self.assertFalse(any(c.startswith(("pvesh set", "pvesh create", "chown")) for c in sb.calls()))
        self.assertFalse((sb.dir / "mnt" / "omv-homelab" / "platform").exists())

    def test_missing_storage_fails(self):
        sb = sandbox(storage_active=False)
        r = sb.run(SCRIPT, env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("Datacenter → Storage → Add → NFS", r.stderr)

    def test_yes_creates_dirs_and_binds(self):
        sb = sandbox()
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        box = sb.dir / "mnt" / "omv-homelab" / "platform"
        self.assertTrue((box / "backups").is_dir())
        self.assertTrue((box / "glitchtip" / "uploads").is_dir())
        calls = sb.calls()
        chown = next(i for i, c in enumerate(calls) if c.startswith("chown -R 100000:100000"))
        bind = next(i for i, c in enumerate(calls) if c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0"))
        reboot = next(i for i, c in enumerate(calls) if c == "pvesh create /nodes/eiyan2/lxc/117/status/reboot")
        self.assertLess(chown, bind)
        self.assertLess(bind, reboot)

    def test_already_bound_is_noop(self):
        sb = Sandbox()
        sb2 = sandbox(mp0=f"{sb.dir}/mnt/omv-homelab/platform,mp=/mnt/omv")
        r = sb2.run(SCRIPT, "--yes", env={"HOMELAB_PVE_MNT": str(sb.dir / "mnt")})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("already bound", r.stdout)
        self.assertFalse(any(c.startswith("pvesh set") for c in sb2.calls()))

    def test_cifs_not_writable_says_which_option(self):
        sb = sandbox(kind="cifs", writable=False)
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("pvesm set omv-homelab --options uid=100000,gid=100000", r.stderr)
        self.assertFalse(any(c.startswith(("pvesm set", "pvesh set", "chown")) for c in sb.calls()))
        self.assertFalse((sb.dir / "mnt" / "omv-homelab" / "platform").exists())

    def test_cifs_writable_binds_without_chown(self):
        sb = sandbox(kind="cifs")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue((sb.dir / "mnt" / "omv-homelab" / "platform" / "backups").is_dir())
        calls = sb.calls()
        self.assertFalse(any(c.startswith("chown") for c in calls))
        self.assertTrue(any(c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0") for c in calls))

    def test_other_mp0_is_refused(self):
        sb = sandbox(mp0="/srv/other,mp=/data")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("different mp0", r.stderr)


if __name__ == "__main__":
    unittest.main()
