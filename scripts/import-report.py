#!/usr/bin/env python3
"""Turns a plan (tofu show -json) after an import into docs/IMPORT-REPORT.md:
which guests import cleanly, and which attributes the plan would still change."""
import datetime
import json
import sys

TYPES = {"proxmox_virtual_environment_container", "proxmox_virtual_environment_vm"}


def diff(before, after, path=""):
    """Paths whose values differ (after == None for computed values is ignored)."""
    if isinstance(before, dict) and isinstance(after, dict):
        for k in sorted(set(before) | set(after)):
            yield from diff(before.get(k), after.get(k), f"{path}.{k}" if path else k)
    elif isinstance(before, list) and isinstance(after, list) and len(before) == len(after):
        for i, (b, a) in enumerate(zip(before, after)):
            yield from diff(b, a, f"{path}[{i}]")
    elif before != after and after is not None:
        yield path, before, after


def report(plan: dict) -> str:
    rows, problems = [], []
    for rc in plan.get("resource_changes", []):
        if rc.get("type") not in TYPES:
            continue
        ch = rc["change"]
        actions = ch.get("actions", [])
        importing = bool(ch.get("importing"))
        if actions in (["no-op"], ["read"]):
            rows.append((rc["address"], "clean" if importing else "already managed, no change"))
            continue
        if "delete" in actions:
            problems.append(f"- **{rc['address']}**: the plan would REPLACE it ({', '.join(actions)}). "
                            "Find the attribute below and put the running value back.")
        changes = list(diff(ch.get("before") or {}, ch.get("after") or {}))
        rows.append((rc["address"], f"{len(changes)} change(s)"))
        for p, b, a in changes[:25]:
            problems.append(f"  - `{rc['address']}` `{p}`: {json.dumps(b)} -> {json.dumps(a)}")
    out = [
        "# Import report",
        "",
        f"Generated {datetime.datetime.now(datetime.timezone.utc):%Y-%m-%d %H:%M} UTC by scripts/import-guests.sh.",
        "A guest is done when it says **clean**. docs/IMPORT.md says how to fix the rest.",
        "",
        "| Guest | Result |",
        "|---|---|",
    ]
    out += [f"| `{a}` | {r} |" for a, r in sorted(rows)]
    if problems:
        out += ["", "## To fix", ""] + problems
    else:
        out += ["", "Every guest imports with no change. Run `scripts/tofu.sh --yes` to record them in the state."]
    return "\n".join(out) + "\n"


if __name__ == "__main__":
    print(report(json.load(sys.stdin)), end="")
