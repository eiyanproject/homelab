#!/usr/bin/env python3
"""Lists the guests a tofu plan would create: `ctid node ip hostname` per line.

    tofu show -json plan.bin | python3 scripts/new-guests.py
"""
import json
import sys

TYPES = {"proxmox_virtual_environment_container", "proxmox_virtual_environment_vm"}


def new_guests(plan: dict):
    for rc in plan.get("resource_changes", []):
        ch = rc.get("change", {})
        if rc.get("type") not in TYPES or "create" not in ch.get("actions", []) or ch.get("importing"):
            continue
        after = ch.get("after") or {}
        init = (after.get("initialization") or [{}])[0]
        ip = "-"
        for cfg in init.get("ip_config") or []:
            for v4 in cfg.get("ipv4") or []:
                if v4.get("address"):
                    ip = v4["address"].split("/")[0]
        yield after.get("vm_id"), after.get("node_name"), ip, init.get("hostname") or after.get("name") or "?"


if __name__ == "__main__":
    for g in new_guests(json.load(sys.stdin)):
        print(*g)
