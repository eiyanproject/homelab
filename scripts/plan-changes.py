#!/usr/bin/env python3
"""Lists what an OpenTofu plan would change inside updated resources, one line
per attribute, with how many resources it touches and one example.

    tofu show -json plan.bin | python3 scripts/plan-changes.py

Used by scripts/tofu.sh after the guard, so an import plan that shows
"N to update" says which attributes differ from the running guests.
Values of attributes named like a password, key, secret or token are hidden.
"""
import collections
import json
import re
import sys

HIDE = re.compile(r"pass|key|secret|token", re.I)


def flat(v, p=""):
    if isinstance(v, dict):
        for k, x in v.items():
            yield from flat(x, f"{p}.{k}" if p else k)
    elif isinstance(v, list):
        for i, x in enumerate(v):
            yield from flat(x, f"{p}[{i}]")
    else:
        yield p, v


def changes(plan: dict) -> dict:
    seen = collections.defaultdict(list)
    for rc in plan.get("resource_changes", []):
        if "update" not in rc["change"]["actions"]:
            continue
        before = dict(flat(rc["change"].get("before") or {}))
        after = dict(flat(rc["change"].get("after") or {}))
        unknown = dict(flat(rc["change"].get("after_unknown") or {}))
        for k in sorted(set(before) | set(after)):
            if unknown.get(k) is True:
                continue  # known only after apply: not a difference we wrote
            if before.get(k) == after.get(k):
                continue
            hide = bool(HIDE.search(k))
            show = (lambda v: "***" if hide else str(v)[:40])
            seen[re.sub(r"\[\d+\]", "[]", k)].append((rc["name"], show(before.get(k)), show(after.get(k))))
    return seen


def main() -> int:
    seen = changes(json.load(sys.stdin))
    if not seen:
        return 0
    print("  attributes the updates would change (count, attribute, example):")
    for k, v in sorted(seen.items(), key=lambda x: (-len(x[1]), x[0])):
        name, b, a = v[0]
        print(f"  {len(v):4}  {k}: e.g. {name} {b} -> {a}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
