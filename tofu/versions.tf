terraform {
  required_version = "= 1.13.10"

  required_providers {
    proxmox = {
      source  = "bpg/proxmox"
      version = "= 0.123.1"
    }
  }

  # State is committed to this (private) repo, encrypted (HOME-2). The
  # passphrase lives on the host in /etc/homelab/secrets.env, never in git.
  # Lose it and the state is unreadable: re-import with scripts/import-guests.sh.
  encryption {
    key_provider "pbkdf2" "main" {
      passphrase = var.state_passphrase
    }
    method "aes_gcm" "main" {
      keys = key_provider.pbkdf2.main
    }
    state {
      method   = method.aes_gcm.main
      enforced = true
    }
    plan {
      method   = method.aes_gcm.main
      enforced = true
    }
  }

  backend "local" {
    path = "state/homelab.tfstate"
  }
}

provider "proxmox" {
  endpoint  = var.pve_endpoint
  api_token = var.pve_api_token
  # The nodes use Proxmox's own self-signed certificate.
  insecure = true
}
