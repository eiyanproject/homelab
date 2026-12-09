# New guests, made with modules/lxc. Existing guests are imported instead:
# see imported-guests.tf and scripts/import-guests.sh.
#
# The address of a new guest is 192.168.0.<ctid>, the lab's convention.
# scripts/tofu.sh refuses to apply when a CTID or address is already in use.

locals {
  new_guests = merge(
    {
      # The platform box (docs/superpowers/specs/2026-12-09-platform-box-design.md):
      # the GitHub Actions runner and GlitchTip on one Docker engine, plus the
      # control panel. Docker inside, so nesting. Sizes: see the design's
      # disk budget (about 3.5 GB at rest, 7 GB peak).
      platform = {
        ctid      = 117
        node      = "eiyan2"
        hostname  = "platform"
        os        = "alpine"
        cores     = 4
        memory_mb = 3072
        swap_mb   = 512
        disk_gb   = 12
        nesting   = true
        keyctl    = false
        tags      = ["ci", "monitoring"]
        firewall = [
          { port = 8000, source = "192.168.0.0/24", comment = "GlitchTip" },
          { port = 8080, source = "192.168.0.0/24", comment = "platform panel" },
        ]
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
        os        = "debian"
        nesting   = false
        keyctl    = false
        tags      = ["throwaway"]
        firewall  = []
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
  template  = each.value.os == "alpine" ? var.alpine_template : var.debian_template
  os_type   = each.value.os
  cores     = each.value.cores
  memory_mb = each.value.memory_mb
  swap_mb   = each.value.swap_mb
  disk_gb   = each.value.disk_gb
  nesting   = each.value.nesting
  keyctl    = each.value.keyctl
  tags      = each.value.tags

  firewall_rules = each.value.firewall
}

output "guests" {
  description = "Every managed guest by name; scripts/gen-inventory.py turns it into the Ansible inventory."
  value       = merge({ for k, m in module.guest : k => m.guest }, local.imported_guests)
}
