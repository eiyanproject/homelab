variable "pve_endpoint" {
  type        = string
  description = "Proxmox API, e.g. https://192.0.2.5:8006/. Written to site.auto.tfvars by scripts/setup-host.sh."
}

variable "pve_api_token" {
  type        = string
  sensitive   = true
  description = "homelab-tofu@pve!tofu=<secret>. From /etc/homelab/secrets.env (TF_VAR_pve_api_token), never in git."
}

variable "state_passphrase" {
  type        = string
  sensitive   = true
  description = "Encrypts the state. From /etc/homelab/secrets.env (TF_VAR_state_passphrase), never in git."
}

variable "debian_template" {
  type        = string
  description = "Template for new Debian guests. Fixed once in site.auto.tfvars: changing it would replace guests made from it."
}

variable "alpine_template" {
  type        = string
  description = "Template for new Alpine guests. Fixed once in site.auto.tfvars, like debian_template."
}

variable "lan_prefix" {
  type        = number
  default     = 24
  description = "Prefix length of the LAN."
}

variable "gateway" {
  type        = string
  description = "LAN gateway for new guests."
}

variable "throwaway" {
  type        = bool
  default     = false
  description = "Create the throwaway test guest (CT 199). Set back to false to destroy it."
}
