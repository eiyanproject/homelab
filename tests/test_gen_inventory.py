"""Tests for scripts/gen-inventory.py."""
import importlib.util
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("gen_inventory", ROOT / "scripts" / "gen-inventory.py")
inv = importlib.util.module_from_spec(spec)
spec.loader.exec_module(inv)

CLUSTER = [
    {"type": "cluster", "name": "lab"},
    {"type": "node", "name": "eiyan", "ip": "192.0.2.5", "local": 1},
    {"type": "node", "name": "eiyan2", "ip": "192.0.2.6"},
]
GUESTS = {
    "runner": {"vmid": 117, "node": "eiyan2", "hostname": "gh-runner", "ip": "192.0.2.117", "type": "lxc", "os": "debian"},
    "jellyfin": {"vmid": 100, "node": "eiyan", "hostname": "Jellyfin", "ip": None, "type": "lxc", "os": "alpine"},
    "omv": {"vmid": 101, "node": "eiyan2", "hostname": "OMV", "ip": None, "type": "vm", "os": "l26"},
}


class GenInventory(unittest.TestCase):
    def test_hosts_reach_their_node(self):
        out = inv.build(GUESTS, CLUSTER)["all"]
        self.assertEqual(out["hosts"]["runner"]["ansible_host"], "192.0.2.6")
        self.assertEqual(out["hosts"]["runner"]["proxmox_vmid"], 117)
        self.assertEqual(out["hosts"]["jellyfin"]["ansible_host"], "192.0.2.5")
        self.assertEqual(out["vars"]["ansible_connection"], "community.proxmox.proxmox_pct_remote")

    def test_vms_are_left_out(self):
        self.assertNotIn("omv", inv.build(GUESTS, CLUSTER)["all"]["hosts"])

    def test_groups_by_os_and_node(self):
        ch = inv.build(GUESTS, CLUSTER)["all"]["children"]
        self.assertIn("jellyfin", ch["alpine"]["hosts"])
        self.assertIn("runner", ch["debian"]["hosts"])
        self.assertIn("runner", ch["eiyan2"]["hosts"])

    def test_log_collector_is_the_nodes_own(self):
        hosts = inv.build(GUESTS, CLUSTER)["all"]["hosts"]
        self.assertEqual(hosts["runner"]["log_collector"], "192.168.0.200")
        self.assertEqual(hosts["jellyfin"]["log_collector"], "192.168.0.201")

    def test_unknown_node_fails(self):
        with self.assertRaises(SystemExit):
            inv.build({"x": {"vmid": 1, "node": "nope", "type": "lxc"}}, CLUSTER)

    def test_yaml_shape(self):
        text = inv.to_yaml(inv.build(GUESTS, CLUSTER))
        self.assertIn('    runner:\n      ansible_host: "192.0.2.6"', text)
        self.assertIn("      proxmox_vmid: 117", text)


if __name__ == "__main__":
    unittest.main()
