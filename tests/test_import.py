"""Tests for scripts/imported-guests.py and scripts/import-report.py."""
import importlib.util
import pathlib
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent


def load(name, file):
    spec = importlib.util.spec_from_file_location(name, ROOT / "scripts" / file)
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


ig = load("imported_guests", "imported-guests.py")
rep = load("import_report", "import-report.py")

CLUSTER = [
    {"vmid": 100, "node": "eiyan", "type": "lxc", "name": "Jellyfin", "ostype": "alpine"},
    {"vmid": 101, "node": "eiyan2", "type": "qemu", "name": "OMV"},
    {"vmid": 113, "node": "eiyan2", "type": "lxc", "name": "catalog"},
    {"vmid": 9000, "node": "eiyan", "type": "qemu", "name": "tmpl", "template": 1},
]


class ImportedGuests(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.tofu = pathlib.Path(self.dir.name)
        (self.tofu / "imported-20261209.tf").write_text(
            'resource "proxmox_virtual_environment_container" "ct_100" {\n}\n'
            'resource "proxmox_virtual_environment_vm" "vm_101" {\n}\n')
        (self.tofu / "imported-guests.tf").write_text('resource "proxmox_virtual_environment_container" "ct_999" {}\n')

    def tearDown(self):
        self.dir.cleanup()

    def test_defined_reads_generated_files_only(self):
        self.assertEqual(sorted(ig.defined(self.tofu)), [100, 101])

    def test_todo_and_pending(self):
        found = ig.defined(self.tofu)
        todo = list(ig.listing(CLUSTER, found, "--todo", set(), set()))
        pending = list(ig.listing(CLUSTER, found, "--pending", set(), {"101"}))
        self.assertEqual(todo, ["113 eiyan2 container catalog"])
        self.assertEqual(pending, ["100 eiyan container Jellyfin"])

    def test_only_filters(self):
        self.assertEqual(list(ig.listing(CLUSTER, {}, "--todo", {"101"}, set())), ["101 eiyan2 vm OMV"])

    def test_render(self):
        text = ig.render(CLUSTER, ig.defined(self.tofu))
        self.assertIn('jellyfin = { vmid = 100, node = "eiyan", hostname = "Jellyfin", ip = null, type = "lxc", os = "alpine" }', text)
        self.assertIn('omv = { vmid = 101, node = "eiyan2"', text)
        self.assertIn('type = "vm"', text)
        self.assertNotIn("catalog", text)


class ImportReport(unittest.TestCase):
    def plan(self, actions, before, after, importing=True):
        ch = {"actions": actions, "before": before, "after": after}
        if importing:
            ch["importing"] = {"id": "eiyan/100"}
        return {"resource_changes": [{"address": "proxmox_virtual_environment_container.ct_100",
                                      "type": "proxmox_virtual_environment_container", "change": ch}]}

    def test_clean(self):
        out = rep.report(self.plan(["no-op"], {"a": 1}, {"a": 1}))
        self.assertIn("| clean |", out)
        self.assertIn("Every guest imports with no change", out)

    def test_changes_listed(self):
        out = rep.report(self.plan(["update"], {"memory": [{"dedicated": 512}]}, {"memory": [{"dedicated": 1024}]}))
        self.assertIn("1 change(s)", out)
        self.assertIn("`memory[0].dedicated`: 512 -> 1024", out)

    def test_replace_flagged(self):
        out = rep.report(self.plan(["delete", "create"], {"x": 1}, {"x": 2}))
        self.assertIn("REPLACE", out)


if __name__ == "__main__":
    unittest.main()
