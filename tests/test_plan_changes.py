"""scripts/plan-changes.py: which attributes an update would change."""
import json
import pathlib
import subprocess
import sys
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent.parent / "scripts" / "plan-changes.py"


def run(plan):
    return subprocess.run([sys.executable, str(SCRIPT)], input=json.dumps(plan), capture_output=True, text=True)


def change(name, before, after, actions=("update",), unknown=None):
    return {"name": name, "change": {"actions": list(actions), "before": before, "after": after,
                                     "after_unknown": unknown or {}}}


class PlanChangesTest(unittest.TestCase):
    def test_groups_and_counts(self):
        plan = {"resource_changes": [
            change("ct_1", {"cpu": [{"units": 1024}], "tags": ["a"]}, {"cpu": [{"units": 100}], "tags": ["a"]}),
            change("ct_2", {"cpu": [{"units": 1024}]}, {"cpu": [{"units": 100}]}),
            change("ct_3", {"x": 1}, {"x": 2}, actions=("no-op",)),
        ]}
        out = run(plan).stdout
        self.assertIn("2  cpu[].units: e.g. ct_1 1024 -> 100", out)
        self.assertNotIn("tags", out)
        self.assertNotIn("ct_3", out)

    def test_hides_secrets_and_skips_unknown(self):
        plan = {"resource_changes": [
            change("ct_1", {"init": {"password": "old"}, "id": "a"}, {"init": {"password": "new"}, "id": None},
                   unknown={"id": True}),
        ]}
        out = run(plan).stdout
        self.assertIn("init.password: e.g. ct_1 *** -> ***", out)
        self.assertNotIn("old", out)
        self.assertNotIn(" id:", out)

    def test_nothing_to_say(self):
        self.assertEqual(run({"resource_changes": []}).stdout, "")


if __name__ == "__main__":
    unittest.main()
