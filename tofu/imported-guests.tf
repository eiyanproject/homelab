# Existing guests brought under OpenTofu by import (HOME-9).
# scripts/import-guests.sh rewrites this list; the resource definitions it
# generates go in imported-*.tf next to it. Empty until the first import run.

locals {
  imported_guests = {}
}
