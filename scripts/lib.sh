#!/usr/bin/env bash
# Shared by every host script in this repo. Sourced, never run on its own.

HOMELAB_SECRETS=${HOMELAB_SECRETS:-/etc/homelab/secrets.env}

say()  { printf '\n\033[36m==>\033[0m %s\n' "$*"; }
warn() { printf '  \033[33mwarning:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[31merror:\033[0m %s\n' "$*" >&2; exit 1; }

# set -e stops on any failing command; say where, instead of exiting silently.
report_failures() {
  set -E
  # shellcheck disable=SC2154 # _rc is set inside the trap text itself
  trap '_rc=$?; printf "\033[31merror:\033[0m %s line %s: \"%s\" failed (exit %s)\n" "$(basename "${BASH_SOURCE[0]:-$0}")" "$LINENO" "$BASH_COMMAND" "$_rc" >&2' ERR
}

require_pve_host() {
  command -v pvesh >/dev/null || die "pvesh not found - run this on a Proxmox host"
}

# repo_root: the checkout this script sits in.
repo_root() { cd "$(dirname "${BASH_SOURCE[1]}")/.." && pwd; }

# self_pull ROOT SCRIPT ARGS...: pull the checkout and re-run the new copy, so
# the script and the files it uses are the version just pulled. Only with --yes.
self_pull() {
  local root=$1 script=$2; shift 2
  [[ "${HOMELAB_NO_PULL:-}" == 1 ]] && return 0
  [[ -e "$root/.git" ]] || return 0
  if [[ -n "$(git -C "$root" status --porcelain --untracked-files=no -- . ':!tofu/state')" ]]; then
    echo "note: $root has local edits - not pulling it"; return 0
  fi
  local before after
  before=$(git -C "$root" rev-parse HEAD)
  git -C "$root" pull --ff-only -q || die "could not pull $root (git -C $root status)"
  after=$(git -C "$root" rev-parse HEAD)
  if [[ "$before" != "$after" ]]; then
    echo "pulled $root to $(git -C "$root" rev-parse --short HEAD); re-running the new copy"
    HOMELAB_NO_PULL=1 exec bash "$script" "$@"
  fi
}

# load_secrets: the values that never go in git. Missing file = empty values;
# each script says which one it needs.
load_secrets() {
  if [[ -f "$HOMELAB_SECRETS" ]]; then
    [[ "$(stat -c %a "$HOMELAB_SECRETS")" == 600 ]] || die "$HOMELAB_SECRETS must be mode 600 (chmod 600 $HOMELAB_SECRETS)"
    set -a
    # shellcheck disable=SC1090
    . "$HOMELAB_SECRETS"
    set +a
  fi
}

# set_secret KEY VALUE: add or replace one line in the secrets file (mode 600).
set_secret() {
  local key=$1 val=$2 dir
  dir=$(dirname "$HOMELAB_SECRETS")
  install -d -m 700 "$dir"
  [[ -f "$HOMELAB_SECRETS" ]] || install -m 600 /dev/null "$HOMELAB_SECRETS"
  local tmp; tmp=$(mktemp "$dir/.secrets.XXXXXX")
  grep -v "^${key}=" "$HOMELAB_SECRETS" > "$tmp" || true
  printf '%s=%q\n' "$key" "$val" >> "$tmp"
  chmod 600 "$tmp"
  mv "$tmp" "$HOMELAB_SECRETS"
}

has_secret() { [[ -f "$HOMELAB_SECRETS" ]] && grep -qE "^$1=.+" "$HOMELAB_SECRETS"; }

# ask_secret KEY PROMPT: read a value without echo and save it as KEY. Never
# printed, never on a command line.
ask_secret() {
  local key=$1 prompt=$2 val
  [[ -t 0 ]] || die "$key is missing and this is not a terminal to ask for it - run this script by hand"
  read -rsp "  $prompt: " val; echo
  [[ -n "$val" ]] || die "nothing entered for $key"
  set_secret "$key" "$val"
  echo "  saved as $key in $HOMELAB_SECRETS"
}

# ct_node CTID: the node the guest is on, or nothing if it does not exist.
ct_node() {
  pvesh get /cluster/resources --type vm --output-format json | python3 -c '
import json, sys
print(next((g["node"] for g in json.load(sys.stdin) if str(g.get("vmid")) == sys.argv[1]), ""))' "$1"
}

# run_on NODE CMD...: run on this node, or over the cluster's root SSH (pct only
# reaches containers on its own node). Arguments keep their quoting either way;
# stdin is passed through.
run_on() {
  local node=$1; shift
  if [[ "$node" == "$(hostname)" ]]; then "$@"; else ssh -o BatchMode=yes "root@$node" "$(printf '%q ' "$@")"; fi
}
