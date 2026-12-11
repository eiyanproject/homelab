#!/usr/bin/env bash
# The dev boxes: copies of the platform box (CT 117) and the wiki box
# (CT 118) in Docker on this PC, for testing the real install end to end
# before it goes near Proxmox (dev/README.md).
#   dev/run.sh [wiki] up        build and start it
#   dev/run.sh [wiki] install   run the real playbook against it (again = an update)
#   dev/run.sh [wiki] check     the playbook in check mode
#   dev/run.sh [wiki] sh        a shell inside it
#   dev/run.sh wiki vaults [DIR]  copy dev/wiki-vaults (or DIR's vaults) into /srv/vaults
#   dev/run.sh wiki login       a stand-in Cloudflare login, then the Outline API key
#   dev/run.sh reset            throw both away, volumes too
set -euo pipefail
cd "$(dirname "$0")"
export MSYS_NO_PATHCONV=1
dc() { docker compose -f compose.yaml --profile wiki "$@"; }
svc=box box=platform-dev play=platform
if [[ "${1:-}" == wiki ]]; then svc=wiki box=wiki-dev play=wiki; shift; fi
case "${1:-}" in
  up)      dc up -d --build "$svc" ;;
  install) dc run --rm ansible ansible-playbook -i /repo/dev/inventory.yml "playbooks/$play.yml" "${@:2}" ;;
  check)   dc run --rm ansible ansible-playbook -i /repo/dev/inventory.yml "playbooks/$play.yml" --check --diff "${@:2}" ;;
  sh)      docker exec -it "$box" sh ;;
  vaults)
    src=${2:-wiki-vaults}
    n=0
    for d in "$src"/*/; do
      docker cp "$d" "$box:/srv/vaults/"
      n=$((n + 1))
    done
    echo "copied $n vault(s) into $box:/srv/vaults" ;;
  login)
    docker cp wiki-login.sh "$box:/tmp/wiki-login.sh"
    docker exec "$box" bash /tmp/wiki-login.sh ;;
  reset)   dc down -v --remove-orphans ;;
  *)       sed -n '2,13p' "$0"; exit 1 ;;
esac
