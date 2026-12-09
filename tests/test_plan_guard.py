"""Tests for scripts/plan-guard.py: python3 -m unittest discover -s tests"""
import importlib.util
import io
import json
import pathlib
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest import mock

ROOT = pathlib.Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("plan_guard", ROOT / "scripts" / "plan-guard.py")
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)

CT = "proxmox_virtual_environment_container"


def rc(address, actions, rtype=CT, tags=None, importing=False, vmid=113):
    change = {"actions": actions, "before": None if actions == ["create"] else {"vm_id": vmid, "tags": tags or []}}
    if importing:
        change["importing"] = {"id": f"eiyan2/{vmid}"}
    return {"address": address, "type": rtype, "change": change}


def run(plan):
    out, err = io.StringIO(), io.StringIO()
    with mock.patch("sys.stdin", io.StringIO(json.dumps(plan))), redirect_stdout(out), redirect_stderr(err):
        code = guard.main()
    return code, out.getvalue(), err.getvalue()


class PlanGuard(unittest.TestCase):
    def test_create_and_update_pass(self):
        code, out, _ = run({"format_version": "1.2", "resource_changes": [
            rc("module.guest[\"runner\"].x", ["create"]),
            rc("proxmox_virtual_environment_container.ct_113", ["update"]),
        ]})
        self.assertEqual(code, 0)
        self.assertIn("1 to create, 1 to update", out)

    def test_replace_of_a_guest_is_refused(self):
        code, _, err = run({"format_version": "1.2", "resource_changes": [
            rc("proxmox_virtual_environment_container.ct_113", ["delete", "create"]),
        ]})
        self.assertEqual(code, 1)
        self.assertIn("replace of guest", err)

    def test_create_before_destroy_replace_is_refused(self):
        code, _, _ = run({"format_version": "1.2", "resource_changes": [
            rc("proxmox_virtual_environment_vm.vm_101", ["create", "delete"], rtype="proxmox_virtual_environment_vm"),
        ]})
        self.assertEqual(code, 1)

    def test_delete_of_a_guest_is_refused(self):
        code, _, err = run({"format_version": "1.2", "resource_changes": [
            rc("proxmox_virtual_environment_container.ct_113", ["delete"]),
        ]})
        self.assertEqual(code, 1)
        self.assertIn("VMID 113", err)

    def test_delete_of_the_throwaway_guest_passes(self):
        code, _, _ = run({"format_version": "1.2", "resource_changes": [
            rc("module.guest[\"throwaway\"].x", ["delete"], tags=["opentofu", "throwaway"], vmid=199),
        ]})
        self.assertEqual(code, 0)

    def test_replace_of_the_throwaway_guest_is_still_refused(self):
        code, _, _ = run({"format_version": "1.2", "resource_changes": [
            rc("module.guest[\"throwaway\"].x", ["delete", "create"], tags=["throwaway"], vmid=199),
        ]})
        self.assertEqual(code, 1)

    def test_imports_are_counted(self):
        code, out, _ = run({"format_version": "1.2", "resource_changes": [
            rc("proxmox_virtual_environment_container.ct_100", ["no-op"], importing=True, vmid=100),
        ]})
        self.assertEqual(code, 0)
        self.assertIn("1 to import", out)

    def test_non_guest_delete_passes(self):
        code, _, _ = run({"format_version": "1.2", "resource_changes": [
            rc("proxmox_virtual_environment_file.x", ["delete"], rtype="proxmox_virtual_environment_file"),
        ]})
        self.assertEqual(code, 0)

    def test_garbage_input(self):
        out, err = io.StringIO(), io.StringIO()
        with mock.patch("sys.stdin", io.StringIO("nope")), redirect_stdout(out), redirect_stderr(err):
            self.assertEqual(guard.main(), 2)


if __name__ == "__main__":
    unittest.main()
