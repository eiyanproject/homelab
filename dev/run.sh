#!/usr/bin/env bash
# The dev box: a copy of the platform box in Docker on this PC, for testing
# the real install end to end before it goes near Proxmox (dev/README.md).
#   dev/run.sh up        build and start it
#   dev/run.sh install   run the real playbook against it (again = an update)
#   dev/run.sh check     the playbook in check mode
#   dev/run.sh sh        a shell inside it
#   dev/run.sh reset     throw it away, volumes too
set -euo pipefail
cd "$(dirname "$0")"
export MSYS_NO_PATHCONV=1
dc() { docker compose -f compose.yaml "$@"; }
case "${1:-}" in
  up)      dc up -d --build box ;;
  install) dc run --rm ansible ansible-playbook -i /repo/dev/inventory.yml playbooks/platform.yml "${@:2}" ;;
  check)   dc run --rm ansible ansible-playbook -i /repo/dev/inventory.yml playbooks/platform.yml --check --diff "${@:2}" ;;
  sh)      docker exec -it platform-dev sh ;;
  reset)   dc down -v --remove-orphans ;;
  *)       sed -n '2,9p' "$0"; exit 1 ;;
esac
