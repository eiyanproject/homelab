#!/usr/bin/env bash
# The dev boxes: copies of the platform box (CT 117), the wiki box (CT 118)
# and the wardrobe box (CT 119) in Docker on this PC, for testing the real install end to end
# before it goes near Proxmox (dev/README.md).
#   dev/run.sh [wiki|wardrobe] up        build and start it
#   dev/run.sh [wiki|wardrobe] install   run the real playbook against it (again = an update)
#   dev/run.sh [wiki|wardrobe] check     the playbook in check mode
#   dev/run.sh [wiki|wardrobe] sh        a shell inside it
#   dev/run.sh wiki vaults [DIR]  copy dev/wiki-vaults (or DIR's vaults) into /srv/vaults
#   dev/run.sh wiki login       a stand-in Cloudflare login, then the Outline API key
#   dev/run.sh wardrobe images COMMIT  build the wardrobe checkout as that version
#   dev/run.sh reset            throw them all away, volumes too
set -euo pipefail
cd "$(dirname "$0")"
export MSYS_NO_PATHCONV=1
dc() { docker compose -f compose.yaml --profile wiki --profile wardrobe "$@"; }
svc=box box=platform-dev play=platform
if [[ "${1:-}" == wiki ]]; then svc=wiki box=wiki-dev play=wiki; shift; fi
if [[ "${1:-}" == wardrobe ]]; then svc="wardrobe wardrobe-registry" box=wardrobe-dev play=wardrobe; shift; fi
case "${1:-}" in
  up)      # shellcheck disable=SC2086 # one or two services
           dc up -d --build $svc ;;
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
  images)  # COMMIT: publish the wardrobe checkout as that version, as its CI does
    c=${2:?a commit of 40 characters} src=${WARDROBE_SRC:-../../wardrobe}
    for i in tagger app; do
      docker build -q --build-arg "COMMIT=${c::7}" --label "org.opencontainers.image.revision=$c" \
        -t "localhost:15000/wardrobe-$i:${c::7}" -t "localhost:15000/wardrobe-$i:latest" -f "$src/deploy/Dockerfile.$i" "$src"
      docker push -q "localhost:15000/wardrobe-$i:${c::7}"
      docker push -q "localhost:15000/wardrobe-$i:latest"
    done ;;
  login)
    docker cp wiki-login.sh "$box:/tmp/wiki-login.sh"
    docker exec "$box" bash /tmp/wiki-login.sh ;;
  reset)   dc down -v --remove-orphans ;;
  *)       sed -n '2,14p' "$0"; exit 1 ;;
esac
