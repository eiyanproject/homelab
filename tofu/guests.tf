# New guests, made with modules/lxc. Existing guests are imported instead:
# see imported-guests.tf and scripts/import-guests.sh.
#
# The address of a new guest is 192.168.0.<ctid>, the lab's convention.
# scripts/tofu.sh refuses to apply when a CTID or address is already in use.

locals {
  new_guests = merge(
    {
      # HOME-12: the self-hosted GitHub Actions runner. Docker inside for
      # job containers and Testcontainers, so nesting.
      runner = {
        ctid      = 117
        node      = "eiyan2"
        hostname  = "gh-runner"
        cores     = 4
        memory_mb = 4096
        swap_mb   = 1024
        disk_gb   = 40
        nesting   = true
        tags      = ["ci"]
      }
      # HOME-19: GlitchTip (web, worker, PostgreSQL, Valkey in Docker).
      glitchtip = {
        ctid      = 118
        node      = "eiyan2"
        hostname  = "glitchtip"
        cores     = 2
        memory_mb = 1024
        swap_mb   = 512
        disk_gb   = 12
        nesting   = true
        tags      = ["monitoring"]
      }
    },
    # HOME-10: the throwaway guest that proves the module creates and destroys.
    # Only the "throwaway" tag lets the plan guard allow its destroy.
    var.throwaway ? {
      throwaway = {
        ctid      = 199
        node      = "eiyan"
        hostname  = "tofu-throwaway"
        cores     = 1
        memory_mb = 256
        swap_mb   = 0
        disk_gb   = 2
        nesting   = false
        tags      = ["throwaway"]
      }
    } : {}
  )
}

module "guest" {
  source   = "./modules/lxc"
  for_each = local.new_guests

  ctid      = each.value.ctid
  node      = each.value.node
  hostname  = each.value.hostname
  ip_cidr   = "192.168.0.${each.value.ctid}/${var.lan_prefix}"
  gateway   = var.gateway
  template  = var.debian_template
  cores     = each.value.cores
  memory_mb = each.value.memory_mb
  swap_mb   = each.value.swap_mb
  disk_gb   = each.value.disk_gb
  nesting   = each.value.nesting
  tags      = each.value.tags
}

output "guests" {
  description = "Every managed guest by name; scripts/gen-inventory.py turns it into the Ansible inventory."
  value       = merge({ for k, m in module.guest : k => m.guest }, local.imported_guests)
}
