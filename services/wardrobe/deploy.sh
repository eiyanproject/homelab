#!/usr/bin/env bash
# Runs inside CT 119 as /opt/wardrobe/deploy.sh and switches the wardrobe app
# between versions. A version is the short commit both images are tagged with;
# its compose file comes out of the app image, so they always belong together.
#
#   deploy.sh update     the newest version; goes back by itself if it doesn't answer
#   deploy.sh rollback   the version before (again = forward)
#   deploy.sh up|stop    start or stop the current version (the OpenRC service)
#   deploy.sh status     which version runs, and its readiness
#   deploy.sh dsn        asks for the GlitchTip DSN, without showing it
#
# The 2 GB disk holds two versions: the current one and the one before.
set -euo pipefail

HOME_DIR=${WARDROBE_HOME:-/opt/wardrobe}
ENV_FILE=${WARDROBE_ENV:-/etc/wardrobe/env}
URL=http://127.0.0.1:8080
WAIT=${WARDROBE_WAIT:-180}
STEP=${WARDROBE_WAIT_STEP:-3}
NEED_MB=500   # one version, when every layer is new
# shellcheck source=/dev/null
[[ ! -f "$HOME_DIR/settings" ]] || . "$HOME_DIR/settings"
export WARDROBE_IMAGES=${WARDROBE_IMAGES:-ghcr.io/eiyanproject/wardrobe}

die() { echo "error: $*" >&2; exit 1; }
read_tag() { cat "$HOME_DIR/$1" 2>/dev/null || true; }

# write_tag FILE TAG: whole or not at all, also on a full disk or a power cut.
write_tag() { echo "$2" > "$HOME_DIR/$1.new" && mv "$HOME_DIR/$1.new" "$HOME_DIR/$1"; }

compose() {  # compose TAG ARGS...
  local tag=$1; shift
  WARDROBE_TAG=$tag docker compose --project-directory "$HOME_DIR" --env-file "$ENV_FILE" -f "$HOME_DIR/compose-$tag.yaml" "$@"
}

# --no-build: only published images, never a build on this small disk.
start() { compose "$1" up -d --no-build --remove-orphans; }

# answers TAG: this version, not the one before, says it is ready.
answers() {
  local metrics
  curl -fsS -m 5 "$URL/readyz" >/dev/null 2>&1 || return 1
  metrics=$(curl -fsS -m 5 "$URL/metrics" 2>/dev/null) || return 1
  grep -q "^wardrobe_build_info{.*commit=\"$1\"" <<<"$metrics"
}

wait_for() {
  local end=$((SECONDS + WAIT))
  until answers "$1"; do
    ((SECONDS < end)) || return 1
    sleep "$STEP"
  done
}

# fetch TAG CURRENT: both images and the compose file, before anything stops.
# If any of it fails, what did arrive goes again: a full disk would stop the
# version that runs from taking photos.
fetch() {
  local free
  free=$(df -Pm "$HOME_DIR" | awk 'NR == 2 {print $4}')
  [[ "$free" -ge "$NEED_MB" ]] ||
    die "$free MB of disk is free and a new version may need $NEED_MB. On the node: pct resize 119 rootfs +1G"
  # shellcheck disable=SC2064 # expand now: the variable is gone by EXIT
  trap "docker rm -f wardrobe-copy >/dev/null 2>&1 || true; keep '$2'" EXIT
  docker rm -f wardrobe-copy >/dev/null 2>&1 || true
  docker pull -q "$WARDROBE_IMAGES-tagger:$1" >/dev/null
  docker pull -q "$WARDROBE_IMAGES-app:$1" >/dev/null
  docker create --name wardrobe-copy "$WARDROBE_IMAGES-app:$1" >/dev/null
  docker cp wardrobe-copy:/usr/share/wardrobe/compose.yaml "$HOME_DIR/compose-$1.yaml" >/dev/null
  docker rm wardrobe-copy >/dev/null
  trap - EXIT
}

# keep TAG...: removes the images and compose files of every other version,
# also what a failed update left behind.
keep() {
  local image tag f
  while read -r image; do
    tag=${image##*:}
    [[ "$image" == "$WARDROBE_IMAGES-"* && " $* " != *" $tag "* ]] || continue
    docker image rm "$image" >/dev/null 2>&1 || true
  done < <(docker images --format '{{.Repository}}:{{.Tag}}')
  for f in "$HOME_DIR"/compose-*.yaml; do
    tag=${f##*/compose-} tag=${tag%.yaml}
    [[ " $* " == *" $tag "* ]] || rm -f "$f"
  done
  docker image prune -f >/dev/null
}

# switch_to TAG FROM: start TAG; if it does not answer, start FROM again.
switch_to() {
  local to=$1 from=$2
  if start "$to" && wait_for "$to"; then
    [[ -z "$from" ]] || write_tag previous "$from"
    write_tag current "$to"
    return 0
  fi
  echo "$to did not answer $URL/readyz within $WAIT s. Its last lines:" >&2
  compose "$to" logs --tail 30 >&2 || true
  [[ -n "$from" ]] || die "$to does not start, and there is no version before it"
  if start "$from" && wait_for "$from"; then
    keep "$from"
    die "went back to $from, which answers again"
  fi
  die "$to does not start, and $from does not answer either"
}

update() {
  local current previous full new
  current=$(read_tag current) previous=$(read_tag previous)
  docker pull -q "$WARDROBE_IMAGES-app:latest" >/dev/null
  full=$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$WARDROBE_IMAGES-app:latest")
  new=${full:0:7}
  [[ "$new" =~ ^[0-9a-f]{7}$ ]] || die "the newest image does not say which commit it is"
  if [[ "$new" == "$current" ]]; then
    start "$current"
    wait_for "$current" || die "$current runs already, but does not answer $URL/readyz"
    echo "nothing new: $current"
    return 0
  fi
  # A third version would not fit, so the oldest goes before the new one comes.
  # "previous" still names it: a rollback fetches it again.
  keep "$new" "$current" latest
  fetch "$new" "$current"
  switch_to "$new" "$current"
  keep "$new" "$current"
  echo "updated: ${current:-nothing} -> $new"
}

rollback() {
  local current previous
  current=$(read_tag current) previous=$(read_tag previous)
  [[ -n "$previous" ]] || die "there is no version before ${current:-this one}"
  [[ -f "$HOME_DIR/compose-$previous.yaml" ]] || fetch "$previous" "$current"
  switch_to "$previous" "$current"
  echo "rolled back: $current -> $previous"
}

dsn() {
  local value tmp
  read -rsp "GlitchTip DSN (not shown): " value; echo
  [[ "$value" =~ ^https?://[^[:space:]\'\"\$]+@[^[:space:]\'\"\$]+/[0-9]+$ ]] || die "that is not a DSN - copy it from GlitchTip, project wardrobe, Settings, Client Keys"
  umask 077
  tmp=$(mktemp "$ENV_FILE.XXXXXX")
  grep -v '^SENTRY_DSN=' "$ENV_FILE" > "$tmp" || true
  printf 'SENTRY_DSN=%s\n' "$value" >> "$tmp"
  mv "$tmp" "$ENV_FILE"
  start "$(read_tag current)"
  echo "saved in $ENV_FILE; the app was restarted"
}

case "${1:-}" in
  update) update ;;
  rollback) rollback ;;
  up) t=$(read_tag current); [[ -z "$t" ]] || start "$t" ;;
  stop) t=$(read_tag current); [[ -z "$t" ]] || compose "$t" stop ;;
  status)
    echo "current  $(read_tag current)"
    echo "before   $(read_tag previous)"
    curl -sS -m 5 "$URL/readyz" || true; echo ;;
  dsn) dsn ;;
  *) sed -n '2,13p' "$0"; exit 1 ;;
esac
