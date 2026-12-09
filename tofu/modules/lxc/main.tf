# One LXC, the way every new system gets its container (replaces create-lxc.sh
# for new guests). Unprivileged, started, on at boot, one static IPv4.

terraform {
  required_providers {
    proxmox = {
      source = "bpg/proxmox"
    }
  }
}

resource "proxmox_virtual_environment_container" "this" {
  node_name     = var.node
  vm_id         = var.ctid
  description   = var.description
  tags          = sort(distinct(concat(["opentofu"], var.tags)))
  unprivileged  = true
  started       = true
  start_on_boot = var.start_on_boot

  features {
    nesting = var.nesting
    keyctl  = var.keyctl
  }

  cpu {
    cores = var.cores
  }

  memory {
    dedicated = var.memory_mb
    swap      = var.swap_mb
  }

  disk {
    datastore_id = var.storage
    size         = var.disk_gb
  }

  network_interface {
    name     = "eth0"
    bridge   = var.bridge
    firewall = length(var.firewall_rules) > 0
  }

  initialization {
    hostname = var.hostname

    ip_config {
      ipv4 {
        address = var.ip_cidr
        gateway = var.gateway
      }
    }

    user_account {
      keys = var.ssh_public_keys
    }
  }

  operating_system {
    template_file_id = var.template
    type             = var.os_type
  }

  # Bind mounts (e.g. the OMV share) can only be set by root@pam, so the host
  # scripts add them with `pct set` and OpenTofu leaves them alone.
  lifecycle {
    ignore_changes = [mount_point]
  }
}

# Inbound firewall, only when rules are given: drop everything else.
resource "proxmox_virtual_environment_firewall_options" "this" {
  count         = length(var.firewall_rules) > 0 ? 1 : 0
  node_name     = var.node
  container_id  = proxmox_virtual_environment_container.this.vm_id
  enabled       = true
  input_policy  = "DROP"
  output_policy = "ACCEPT"
}

resource "proxmox_virtual_environment_firewall_rules" "this" {
  count        = length(var.firewall_rules) > 0 ? 1 : 0
  node_name    = var.node
  container_id = proxmox_virtual_environment_container.this.vm_id

  dynamic "rule" {
    for_each = var.firewall_rules
    content {
      type    = "in"
      action  = "ACCEPT"
      proto   = "tcp"
      dport   = tostring(rule.value.port)
      source  = rule.value.source
      comment = rule.value.comment
    }
  }
}
