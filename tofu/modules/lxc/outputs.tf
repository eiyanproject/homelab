output "guest" {
  description = "What the Ansible inventory needs about this guest."
  value = {
    vmid     = proxmox_virtual_environment_container.this.vm_id
    node     = var.node
    hostname = var.hostname
    ip       = split("/", var.ip_cidr)[0]
    type     = "lxc"
    os       = var.os_type
  }
}
