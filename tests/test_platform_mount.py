"""scripts/platform-mount.sh and the bind-share.sh it runs, against stand-ins
for Proxmox. State lives in flag files, so a CIFS remount with the new options
makes the share writable for the CT's root."""
import json
import os
import unittest

from shellstub import ON_WINDOWS, Sandbox

SCRIPT = "scripts/platform-mount.sh"
RESOURCES = json.dumps([{"vmid": 117, "node": "eiyan2", "type": "lxc"}])
NODES = json.dumps([{"node": "eiyan", "status": "online"}, {"node": "eiyan2", "status": "online"}])


def sandbox(mp0="", shares=("omv-homelab",), kind="nfs", writable=True, fixable=True,
            running=True, stored=None):
    """shares: the NFS/CIFS storages in pvesm status. writable: uid 100000 can
    write now. fixable: it can once the CIFS options are set."""
    sb = Sandbox()
    st = sb.dir / "state"
    st.mkdir()
    if writable:
        (st / "writable").touch()
    rows = "".join(f'echo "{s} {kind} active 100 10 90 10%"; ' for s in shares)
    sb.stub("pvesm", f"""
case "$1" in
  status) echo "Name Type Status Total Used Available %"; echo "local dir active 1 1 1 1%"; {rows}true ;;
  set) {'touch "' + str(st) + '/writable"' if fixable else 'true'} ;;
esac""")
    sb.stub("setpriv", f'[ -e "{st}/writable" ]')
    config = json.dumps({"hostname": "platform", **({"mp0": mp0} if mp0 else {})})
    status = json.dumps({"status": "running" if running else "stopped"})
    sb.stub("pvesh", f"""
case "$1 $2" in
  "get /cluster/resources") echo '{RESOURCES}' ;;
  "get /nodes/eiyan2/lxc/117/config") echo '{config}' ;;
  "get /nodes/eiyan2/lxc/117/status/current") echo '{status}' ;;
  "get /nodes") echo '{NODES}' ;;
  "get /storage/omv-homelab") echo '{{"options": "vers=3.0,uid=0"}}' ;;
esac""")
    sb.stub("hostname", "echo eiyan2")
    sb.stub("ssh", 'shift 3; eval "$*"')  # run "on the other node" here
    sb.stub("mountpoint", "true")
    sb.stub("umount")
    sb.stub("chown")
    sb.stub("pct")
    sec = sb.dir / "secrets.env"
    if stored:
        sec.write_text(f"OMV_STORAGE={stored}\n")
        os.chmod(sec, 0o600)
    return sb


def box(sb):
    return sb.dir / "mnt" / "omv-homelab" / "platform"


@unittest.skipIf(ON_WINDOWS, "runs bash with stub commands; CI runs it on Linux")
class PlatformMountTest(unittest.TestCase):
    def env(self, sb):
        return {"HOMELAB_PVE_MNT": str(sb.dir / "mnt"), "HOMELAB_SECRETS": str(sb.dir / "secrets.env"),
                "HOMELAB_WAIT_STEP": "0"}

    def changed(self, sb):
        return [c for c in sb.calls() if c.startswith(("pvesm set", "pvesh set", "pvesh create", "chown", "umount"))]

    def test_plan_only_changes_nothing(self):
        sb = sandbox(stored="omv-homelab")
        r = sb.run(SCRIPT, env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(f"pct set 117 -mp0 {box(sb)},mp=/mnt/omv", r.stdout)
        self.assertIn("restart", r.stdout)
        self.assertEqual(self.changed(sb), [])
        self.assertFalse(box(sb).exists())

    def test_no_share_storage_is_not_an_error(self):
        sb = sandbox(shares=())
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("no NFS or CIFS storage", r.stdout)
        self.assertEqual(self.changed(sb), [])

    def test_plan_without_a_stored_choice_lists_them(self):
        sb = sandbox(shares=("omv-homelab", "omv-media"))
        r = sb.run(SCRIPT, env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("--yes asks which one: omv-homelab omv-media", r.stdout)

    def test_choosing_needs_a_terminal(self):
        sb = sandbox()
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("--storage", r.stderr)
        self.assertEqual(self.changed(sb), [])

    def test_inactive_stored_storage_fails(self):
        sb = sandbox(stored="gone")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("storage gone is not active", r.stderr)

    def test_nfs_creates_dirs_binds_restarts_and_remembers(self):
        sb = sandbox()
        r = sb.run(SCRIPT, "--storage", "omv-homelab", "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue((box(sb) / "backups").is_dir())
        self.assertTrue((box(sb) / "glitchtip" / "uploads").is_dir())
        self.assertIn("OMV_STORAGE=omv-homelab", (sb.dir / "secrets.env").read_text())
        calls = sb.calls()
        chown = next(i for i, c in enumerate(calls) if c.startswith("chown -R 100000:100000"))
        bind = next(i for i, c in enumerate(calls) if c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0"))
        reboot = next(i for i, c in enumerate(calls) if c == "pvesh create /nodes/eiyan2/lxc/117/status/reboot")
        probe = next(i for i, c in enumerate(calls) if c.startswith("pct exec 117 -- sh -c touch '/mnt/omv/.bind-probe'"))
        self.assertLess(chown, bind)
        self.assertLess(bind, reboot)
        self.assertLess(reboot, probe)

    def test_stored_choice_is_used(self):
        sb = sandbox(stored="omv-homelab")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(any(c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0") for c in sb.calls()))

    def test_already_bound_changes_only_folders(self):
        sb0 = Sandbox()
        sb = sandbox(mp0=f"{sb0.dir}/mnt/omv-homelab/platform,mp=/mnt/omv", stored="omv-homelab")
        env = dict(self.env(sb), HOMELAB_PVE_MNT=str(sb0.dir / "mnt"))
        r = sb.run(SCRIPT, "--yes", env=env)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("(already)", r.stdout)
        self.assertFalse(any(c.startswith(("pvesh set", "pvesh create")) for c in sb.calls()))

    def test_stopped_ct_is_bound_but_not_started(self):
        sb = sandbox(stored="omv-homelab", running=False)
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(any(c.startswith("pvesh set") for c in sb.calls()))
        self.assertFalse(any(c.startswith("pvesh create") for c in sb.calls()))

    def test_cifs_plan_says_it_will_set_the_options(self):
        sb = sandbox(kind="cifs", writable=False, stored="omv-homelab")
        r = sb.run(SCRIPT, env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("uid=100000,gid=100000,file_mode=0770,dir_mode=0770", r.stdout)
        self.assertEqual(self.changed(sb), [])

    def test_cifs_not_writable_is_fixed_then_bound(self):
        sb = sandbox(kind="cifs", writable=False, stored="omv-homelab")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        # its own options kept, the old uid replaced
        opts = next(i for i, c in enumerate(calls)
                    if c == "pvesm set omv-homelab --options vers=3.0,uid=100000,gid=100000,file_mode=0770,dir_mode=0770")
        remounts = [i for i, c in enumerate(calls) if c.startswith("pvesm status") and i > opts]
        self.assertGreaterEqual(len(remounts), 2)  # both nodes
        bind = next(i for i, c in enumerate(calls) if c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0"))
        self.assertLess(opts, bind)
        self.assertFalse(any(c.startswith("chown") for c in calls))

    def test_cifs_still_not_writable_names_the_omv_user(self):
        sb = sandbox(kind="cifs", writable=False, fixable=False, stored="omv-homelab")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("OMV user", r.stderr)
        self.assertFalse(any(c.startswith("pvesh set") for c in sb.calls()))

    def test_cifs_writable_binds_without_touching_the_storage(self):
        sb = sandbox(kind="cifs", stored="omv-homelab")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 0, r.stderr)
        calls = sb.calls()
        self.assertFalse(any(c.startswith(("chown", "pvesm set", "umount")) for c in calls))
        self.assertTrue(any(c.startswith("pvesh set /nodes/eiyan2/lxc/117/config -mp0") for c in calls))

    def test_other_mp0_is_refused(self):
        sb = sandbox(mp0="/srv/other,mp=/data", stored="omv-homelab")
        r = sb.run(SCRIPT, "--yes", env=self.env(sb))
        self.assertEqual(r.returncode, 1)
        self.assertIn("uses mp0 for something else", r.stderr)


if __name__ == "__main__":
    unittest.main()
