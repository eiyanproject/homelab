# Guests made by a host script instead of OpenTofu, listed here so the Ansible
# inventory has them. scripts/import-guests.sh never imports these.
#
# platform (CT 117): privileged with nesting and mount=cifs so its panel can
# mount the OMV share itself. On a privileged CT only root@pam may set
# feature flags, never an API token, so scripts/create-lxc.sh makes it with
# pct (same size, address and firewall as a modules/lxc guest).
#
# wiki (CT 118): unprivileged, but Docker needs keyctl, and an API token may
# set no feature flag but nesting. scripts/create-wiki.sh makes it with pct.
#
# wardrobe (CT 119): the same reason; scripts/create-wardrobe.sh makes it.

locals {
  host_guests = {
    platform = { vmid = 117, node = "eiyan2", hostname = "platform", ip = "192.168.0.117", type = "lxc", os = "alpine" }
    wiki     = { vmid = 118, node = "eiyan", hostname = "wiki", ip = "192.168.0.118", type = "lxc", os = "alpine" }
    wardrobe = { vmid = 119, node = "eiyan", hostname = "wardrobe", ip = "192.168.0.119", type = "lxc", os = "alpine" }
  }
}
