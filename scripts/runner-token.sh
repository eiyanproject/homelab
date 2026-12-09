#!/usr/bin/env bash
# Mints a GitHub runner registration token (valid ~1 hour) for each repo in
# the platform panel's repo list and puts it in the platform box (CT 117). The
# long-lived GitHub token (GH_RUNNER_PAT in /etc/homelab/secrets.env) stays on
# this host: the runner and its jobs only ever see the short-lived
# registration token. The repo list is read with the panel's host-timer key
# (PLATFORM_READ_KEY, which can read that list and nothing else).
#
# RUN THIS ON THE PROXMOX HOST, in the checkout.
#   scripts/runner-token.sh                          # plan only
#   scripts/runner-token.sh --yes                    # mint and push now
#   scripts/runner-token.sh --install-timer --yes    # every 30 minutes from now on
set -euo pipefail

CTID=${RUNNER_CTID:-117}
PANEL=${PLATFORM_PANEL_URL:-http://192.168.0.117:8080}
DEST=/etc/gh-runner/tokens

main() {
  local here root
  here=$(cd "$(dirname "$0")" && pwd)
  root=$(cd "$here/.." && pwd)
  # shellcheck source=lib.sh
  source "$here/lib.sh"
  report_failures

  local confirm=no timer=no quiet=no
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --yes) confirm=yes; shift ;;
      --install-timer) timer=yes; shift ;;
      --quiet) quiet=yes; shift ;;
      -h|--help) sed -n '2,14p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  load_secrets

  local repos node
  node=$(pvesh get /cluster/resources --type vm --output-format json | python3 -c '
import json, sys
for g in json.load(sys.stdin):
    if str(g.get("vmid")) == sys.argv[1]: print(g["node"])' "$CTID")
  [[ -n "$node" ]] || die "platform CT $CTID does not exist yet - scripts/tofu.sh --yes first"

  [[ -n "${PLATFORM_READ_KEY:-}" ]] ||
    die "create the host-timer key on the box (platform-panel addkey --name host-timer --actions runner_repos) and save it as PLATFORM_READ_KEY in $HOMELAB_SECRETS"
  repos=$(curl -fsS -m 10 -H "Authorization: Bearer $PLATFORM_READ_KEY" "$PANEL/api/v1/runner/repos" |
    python3 -c 'import json, sys; print("\n".join(json.load(sys.stdin)["repos"]))') ||
    die "could not read the repo list from the panel at $PANEL - is it up, and is PLATFORM_READ_KEY right?"
  [[ -n "$repos" ]] || die "the panel lists no repos - add one on its Settings page"

  if [[ "$quiet" != yes ]]; then
    echo "  platform CT $CTID on $node"
    echo "  repos       $(tr '\n' ' ' <<<"$repos")(from the panel)"
    echo "  token       GH_RUNNER_PAT $( [[ -n "${GH_RUNNER_PAT:-}" ]] && echo set || echo MISSING) in $HOMELAB_SECRETS"
    echo "  timer       $(systemctl is-active homelab-runner-token.timer 2>/dev/null || echo none)"
  fi
  [[ -n "${GH_RUNNER_PAT:-}" ]] || die "add GH_RUNNER_PAT to $HOMELAB_SECRETS (see docs/PLATFORM.md)"
  if [[ "$confirm" != yes ]]; then echo; echo "plan only. re-run with --yes."; exit 0; fi

  if [[ "$timer" == yes ]]; then
    cat > /etc/systemd/system/homelab-runner-token.service <<UNIT
[Unit]
Description=Refresh GitHub runner registration tokens (eiyanproject/homelab)
After=network-online.target

[Service]
Type=oneshot
ExecStart=$root/scripts/runner-token.sh --yes --quiet
UNIT
    cat > /etc/systemd/system/homelab-runner-token.timer <<'UNIT'
[Unit]
Description=Refresh GitHub runner registration tokens every 30 minutes

[Timer]
OnBootSec=1min
OnUnitActiveSec=30min

[Install]
WantedBy=timers.target
UNIT
    systemctl daemon-reload
    systemctl enable --now homelab-runner-token.timer
    echo "timer installed: systemctl list-timers homelab-runner-token.timer"
  fi

  local repo tok tmp inst
  tmp=$(mktemp)
  # shellcheck disable=SC2064 # expand now: the variable is local to main, gone by EXIT
  trap "rm -f '$tmp'" EXIT
  while read -r repo; do
    inst=${repo/\//__}
    tok=$(curl -fsS -X POST \
      -H "Authorization: Bearer $GH_RUNNER_PAT" -H "Accept: application/vnd.github+json" \
      -H "X-GitHub-Api-Version: 2022-11-28" \
      "https://api.github.com/repos/$repo/actions/runners/registration-token" \
      | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') \
      || die "GitHub refused a registration token for $repo - does the token have Administration: read and write on it?"
    printf '%s' "$tok" > "$tmp"
    if [[ "$node" == "$(hostname)" ]]; then
      pct exec "$CTID" -- install -d -m 700 "$DEST"
      pct push "$CTID" "$tmp" "$DEST/$inst" --perms 600
    else
      # pct only reaches containers on its own node; cluster nodes trust each other's root key.
      ssh -o BatchMode=yes "root@$node" "pct exec $CTID -- install -d -m 700 $DEST && pct exec $CTID -- sh -c 'umask 077; cat > $DEST/$inst'" < "$tmp"
    fi
    [[ "$quiet" == yes ]] || echo "  $repo: token pushed to CT $CTID:$DEST/$inst"
  done <<<"$repos"
}

main "$@"
