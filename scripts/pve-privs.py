#!/usr/bin/env python3
"""Prints the privileges for the HomelabTofu role, keeping only the ones this
Proxmox version knows (names change between releases, e.g. VM.Monitor in PVE 9).
Reads the full list from the built-in Administrator role."""
import json
import subprocess
import sys

WANTED = [
    "Datastore.Allocate", "Datastore.AllocateSpace", "Datastore.AllocateTemplate", "Datastore.Audit",
    "Pool.Allocate", "Pool.Audit", "SDN.Use", "Sys.Audit", "Sys.Console", "Sys.Modify",
    "VM.Allocate", "VM.Audit", "VM.Backup", "VM.Clone", "VM.Config.CDROM", "VM.Config.CPU",
    "VM.Config.Cloudinit", "VM.Config.Disk", "VM.Config.HWType", "VM.Config.Memory",
    "VM.Config.Network", "VM.Config.Options", "VM.Console", "VM.Migrate", "VM.PowerMgmt",
    "VM.Snapshot", "VM.Snapshot.Rollback", "VM.GuestAgent.Audit", "VM.Monitor",
]


def known() -> set:
    out = subprocess.run(["pveum", "role", "list", "--output-format", "json"],
                         check=True, capture_output=True, text=True).stdout
    for role in json.loads(out):
        if role.get("roleid") == "Administrator":
            return set(role.get("privs", "").split(","))
    sys.exit("pve-privs: no Administrator role in pveum role list")


if __name__ == "__main__":
    have = known()
    print(",".join(p for p in WANTED if p in have))
