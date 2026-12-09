variable "ctid" {
  type        = number
  description = "Proxmox VMID of the container."
}

variable "node" {
  type        = string
  description = "Cluster node to create it on (eiyan or eiyan2)."
}

variable "hostname" {
  type = string
  validation {
    condition     = can(regex("^[a-z0-9][a-z0-9-]*$", var.hostname))
    error_message = "hostname: lowercase letters, digits and -."
  }
}

variable "ip_cidr" {
  type        = string
  description = "Static IPv4 with prefix, e.g. 192.0.2.10/24."
  validation {
    condition     = can(cidrhost(var.ip_cidr, 0))
    error_message = "ip_cidr must be an address with its prefix, e.g. 192.0.2.10/24."
  }
}

variable "gateway" {
  type = string
}

variable "template" {
  type        = string
  description = "Template file id, e.g. local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst. Changing it replaces the guest."
}

variable "os_type" {
  type    = string
  default = "debian"
}

variable "cores" {
  type    = number
  default = 1
}

variable "memory_mb" {
  type        = number
  description = "Memory cap in MiB."
}

variable "swap_mb" {
  type    = number
  default = 512
}

variable "disk_gb" {
  type    = number
  default = 8
}

variable "storage" {
  type    = string
  default = "local-lvm"
}

variable "bridge" {
  type    = string
  default = "vmbr0"
}

variable "nesting" {
  type        = bool
  default     = false
  description = "Needed to run Docker inside the container."
}

variable "start_on_boot" {
  type    = bool
  default = true
}

variable "tags" {
  type    = list(string)
  default = []
}

variable "description" {
  type    = string
  default = "Managed by OpenTofu (eiyanproject/homelab)."
}

variable "ssh_public_keys" {
  type    = list(string)
  default = []
}

variable "keyctl" {
  type        = bool
  default     = false
  description = "keyctl feature; only if Docker in the container fails on keyring calls."
}

variable "firewall_rules" {
  type = list(object({
    port    = number
    source  = string
    comment = string
  }))
  default     = []
  description = "Inbound TCP allowed (port from source). Non-empty turns the CT firewall on with input DROP."
}
