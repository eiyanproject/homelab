# Adding a new system (HOME-10)

New guests come from OpenTofu instead of a per-system `create-lxc.sh`.
Existing systems keep their scripts until the maintenance project moves them.

1. **Pick a CTID and check memory.** Free CTIDs: see `pct list` on both nodes
   (or monitoring). The address is `192.168.0.<ctid>`. Read free memory first:
   `curl -s 'http://192.168.0.200:8428/api/v1/query' --data-urlencode 'query=max by (host)(memory_memtotal{object="nodes"} - memory_memused{object="nodes"})'`.
   Memory-hungry guests go on eiyan2, CPU-heavy ones on eiyan.
2. **Add it to `tofu/guests.tf`** under `new_guests`:
   ```hcl
   myapp = {
     ctid      = 120
     node      = "eiyan2"
     hostname  = "myapp"
     cores     = 2
     memory_mb = 1024
     swap_mb   = 512
     disk_gb   = 8
     nesting   = true   # only if it runs Docker
     tags      = ["myapp"]
   }
   ```
3. **Add its role** in `ansible/roles/<name>` and a playbook
   `ansible/playbooks/<name>.yml` that runs `base` first. Follow
   `roles/platform`: secrets generated inside the container, Docker logs to
   journald on Debian (systemd) or syslog on Alpine (OpenRC), a backup with
   a restore test, `/metrics`.
4. **Record** its address and keys in `docs/ENDPOINTS.md`.
5. **Commit, push, then on the host:**
   ```bash
   scripts/tofu.sh                 # plan: 1 to create
   scripts/tofu.sh --yes           # refuses if the CTID or address is taken
   scripts/ansible.sh <name>       # check
   scripts/ansible.sh <name> --yes
   ```
6. **Register `/metrics`** with homelab-monitoring on both nodes
   (`register-service.sh --ctid 200 ...` and `--ctid 201 ...`).

Removing a system is a deliberate act: delete its entry, and the guard will
refuse the destroy. Tag the guest `throwaway` first (in the entry's `tags`,
apply), then remove the entry and apply again.
