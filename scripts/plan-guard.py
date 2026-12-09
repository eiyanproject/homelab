#!/usr/bin/env python3
"""Refuse an OpenTofu plan that would destroy or replace a guest.

Reads `tofu show -json <planfile>` on stdin. Exit 0 = safe to apply, 1 = refused,
2 = the input was not a plan. A guest tagged "throwaway" may be destroyed: that
is how the HOME-10 test guest goes away again.

    tofu show -json plan.bin | python3 scripts/plan-guard.py
"""
import json
import sys

GUEST_TYPES = {
    "proxmox_virtual_environment_container",
    "proxmox_virtual_environment_vm",
}


def guest_name(change: dict) -> str:
    before = change.get("change", {}).get("before") or {}
    vmid = before.get("vm_id")
    host = before.get("name")
    init = before.get("initialization")
    if not host and isinstance(init, list) and init:
        host = init[0].get("hostname")
    return f"{change['address']} (VMID {vmid}{', ' + host if host else ''})"


def tags_of(change: dict) -> list:
    before = change.get("change", {}).get("before") or {}
    return list(before.get("tags") or [])


def check(plan: dict) -> tuple[list[str], list[str]]:
    """Returns (refused, summary)."""
    refused, summary = [], []
    counts = {"create": 0, "update": 0, "delete": 0, "replace": 0, "import": 0}
    for rc in plan.get("resource_changes", []):
        actions = rc.get("change", {}).get("actions", [])
        if rc.get("change", {}).get("importing"):
            counts["import"] += 1
        if actions == ["no-op"] or actions == ["read"]:
            continue
        if "delete" in actions and "create" in actions:
            kind = "replace"
        elif "delete" in actions:
            kind = "delete"
        elif "create" in actions:
            kind = "create"
        else:
            kind = "update"
        counts[kind] += 1
        summary.append(f"{kind:8} {rc['address']}")
        if rc.get("type") in GUEST_TYPES and kind in ("delete", "replace"):
            if kind == "delete" and "throwaway" in tags_of(rc):
                continue
            refused.append(f"{kind} of guest {guest_name(rc)}")
    summary.insert(0, ", ".join(f"{v} to {k}" for k, v in counts.items()))
    return refused, summary


def main() -> int:
    try:
        plan = json.load(sys.stdin)
    except json.JSONDecodeError as exc:
        print(f"plan-guard: input is not JSON: {exc}", file=sys.stderr)
        return 2
    if "resource_changes" not in plan and "format_version" not in plan:
        print("plan-guard: input is not a tofu plan", file=sys.stderr)
        return 2
    refused, summary = check(plan)
    for line in summary:
        print("  " + line)
    if refused:
        print("\nREFUSED - this plan would remove a guest:", file=sys.stderr)
        for r in refused:
            print("  " + r, file=sys.stderr)
        print("A replace usually means a setting that Proxmox can only change by\n"
              "recreating the guest (template, disk storage, unprivileged). Put the\n"
              "running value back in the .tf file, or add that attribute to the\n"
              "resource's lifecycle ignore_changes. Never apply this plan.", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
