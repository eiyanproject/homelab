# New guests, made with modules/lxc. Existing guests are imported instead:
# see imported-guests.tf and scripts/import-guests.sh.
#
# The address of a new guest is 192.168.0.<ctid>, the lab's convention.
# scripts/tofu.sh refuses to apply when a CTID or address is already in use.

locals {
  new_guests = merge(
    {
      # The platform box (CT 117) is not made here: it is privileged with
      # nesting and mount=cifs so its panel can mount the OMV share, and on a
      # privileged CT only root@pam may set feature flags - never a token.
      # scripts/create-lxc.sh makes it with pct; host-guests.tf lists it.
      # The wiki box (CT 118) likewise: Docker needs keyctl, which only
      # root@pam may set (scripts/create-wiki.sh).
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
  value       = merge({ for k, m in module.guest : k => m.guest }, local.imported_guests, local.host_guests)
}
