#!/usr/bin/env bash
# Pairs the wiki box's Syncthing (CT 118) with the vault hub (CT 107) and
# shares every folder the hub holds with it. The wiki side auto-accepts them,
# receive-only, into /srv/vaults/<folder> (the wiki role's Syncthing
# defaults), where wiki-sync picks them up. Run every 15 minutes by a timer,
# so a vault added to the hub reaches the wiki without anyone doing anything.
#
# Only adds: never removes a device or a folder share, never changes a
# folder's type on the hub. The hub's Syncthing API key (HUB_SYNCTHING_API_KEY
# in /etc/homelab/secrets.env) stays on this host; it is sent in a header,
# never on a command line.
#
# RUN THIS ON THE PROXMOX HOST, in the checkout.
#   scripts/wiki-pair.sh                          # plan only
#   scripts/wiki-pair.sh --yes                    # pair and share now
#   scripts/wiki-pair.sh --install-timer --yes    # and every 15 minutes from now on
set -euo pipefail

CTID=${WIKI_CTID:-118}
HUB=${HUB_SYNCTHING_URL:-http://192.168.0.36:8384}
HUB_ADDR=${HUB_SYNCTHING_ADDR:-tcp://192.168.0.36:22000}
WIKI_ADDR=${WIKI_SYNCTHING_ADDR:-tcp://192.168.0.118:22000}
TIMER=homelab-wiki-pair
UNITS=${HOMELAB_UNIT_DIR:-/etc/systemd/system}   # tests point this elsewhere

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
      -h|--help) sed -n '2,17p' "$0"; exit 0 ;;
      *) die "unknown argument: $1" ;;
    esac
  done
  require_pve_host
  load_secrets
  [[ -n "${HUB_SYNCTHING_API_KEY:-}" ]] ||
    die "HUB_SYNCTHING_API_KEY missing from $HOMELAB_SECRETS (CT 107's Syncthing: Actions -> Settings -> General -> API Key; docs/WIKI.md)"

  local node
  node=$(ct_node "$CTID")
  [[ -n "$node" ]] || die "the wiki CT $CTID does not exist yet - scripts/create-lxc.sh wiki --yes first"

  local wiki_id hub_id hub_devices folders wiki_devices
  wiki_id=$(wst "$node" show system | python3 -c 'import json, sys; print(json.load(sys.stdin)["myID"])') ||
    die "could not read the wiki box's Syncthing ID (is CT $CTID running? rc-service wiki status)"
  hub_id=$(hub GET /rest/system/status | python3 -c 'import json, sys; print(json.load(sys.stdin)["myID"])') ||
    die "could not reach the hub's Syncthing at $HUB - is CT 107 up, and is HUB_SYNCTHING_API_KEY right?"
  hub_devices=$(hub GET /rest/config/devices)
  folders=$(hub GET /rest/config/folders)
  wiki_devices=$(wst "$node" config devices list)

  local hub_knows=no wiki_knows=no missing
  python3 -c 'import json, sys; sys.exit(not any(d["deviceID"] == sys.argv[1] for d in json.loads(sys.argv[2])))' \
    "$wiki_id" "$hub_devices" && hub_knows=yes
  grep -qx "$hub_id" <<<"$wiki_devices" && wiki_knows=yes
  # Folder IDs the hub does not yet share with the wiki, one per line.
  missing=$(python3 -c '
import json, sys
for f in json.loads(sys.argv[2]):
    if not any(d["deviceID"] == sys.argv[1] for d in f.get("devices", [])):
        print(f["id"])' "$wiki_id" "$folders")

  if [[ "$quiet" != yes ]]; then
    echo "  wiki CT $CTID on $node, Syncthing ${wiki_id:0:7}"
    echo "  hub         $HUB, Syncthing ${hub_id:0:7}, $(python3 -c 'import json, sys; print(len(json.loads(sys.argv[1])))' "$folders") folder(s)"
    echo "  hub -> wiki $( [[ $hub_knows == yes ]] && echo "known" || echo "TO ADD (as \"wiki\", $WIKI_ADDR)")"
    echo "  wiki -> hub $( [[ $wiki_knows == yes ]] && echo "known" || echo "TO ADD (as \"hub\", $HUB_ADDR, auto-accept)")"
    echo "  to share    $( [[ -n "$missing" ]] && tr '\n' ' ' <<<"$missing" || echo "none - every folder is shared")"
    echo "  timer       $(systemctl is-active "$TIMER.timer" 2>/dev/null || echo none)"
  fi
  if [[ "$confirm" != yes ]]; then echo; echo "plan only. re-run with --yes."; exit 0; fi

  if [[ "$timer" == yes ]]; then
    cat > "$UNITS/$TIMER.service" <<UNIT
[Unit]
Description=Share the hub's vaults with the wiki box (eiyanproject/homelab)
After=network-online.target

[Service]
Type=oneshot
ExecStart=$root/scripts/wiki-pair.sh --yes --quiet
UNIT
    cat > "$UNITS/$TIMER.timer" <<'UNIT'
[Unit]
Description=Share the hub's vaults with the wiki box every 15 minutes

[Timer]
OnBootSec=2min
OnUnitActiveSec=15min

[Install]
WantedBy=timers.target
UNIT
    systemctl daemon-reload
    systemctl enable --now "$TIMER.timer"
    echo "timer installed: systemctl list-timers $TIMER.timer"
  fi

  if [[ $wiki_knows == no ]]; then
    wst "$node" config devices add --device-id "$hub_id" --name hub --addresses "$HUB_ADDR" --auto-accept-folders
    echo "  wiki box: added the hub ${hub_id:0:7} (auto-accepts its folders)"
  fi
  local body fid path
  if [[ $hub_knows == no ]]; then
    body=$(hub GET /rest/config/defaults/device | python3 -c '
import json, sys
d = json.load(sys.stdin)
d.update(deviceID=sys.argv[1], name="wiki", addresses=[sys.argv[2]])
print(json.dumps(d))' "$wiki_id" "$WIKI_ADDR")
    hub POST /rest/config/devices "$body" >/dev/null
    echo "  hub: added the wiki box ${wiki_id:0:7}"
  fi
  while read -r fid; do
    [[ -n "$fid" ]] || continue
    # The folder's current device list plus the wiki; PATCH replaces the list.
    body=$(python3 -c '
import json, sys
f = next(f for f in json.loads(sys.argv[3]) if f["id"] == sys.argv[2])
print(json.dumps({"devices": f.get("devices", []) + [{"deviceID": sys.argv[1]}]}))' "$wiki_id" "$fid" "$folders")
    path=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$fid")
    hub PATCH "/rest/config/folders/$path" "$body" >/dev/null
    echo "  hub: shared folder $fid with the wiki box"
  done <<<"$missing"
  [[ "$quiet" == yes ]] || echo "done - shared folders arrive in CT $CTID:/srv/vaults within a minute or two"
}

# hub METHOD PATH [JSON]: the hub's Syncthing REST API. The key goes in through
# a header file, so it never shows in the process list.
hub() {
  local extra=()
  [[ $# -ge 3 ]] && extra=(-H 'Content-Type: application/json' --data-binary "$3")
  curl -fsS -m 15 -X "$1" -H @<(printf 'X-API-Key: %s\n' "$HUB_SYNCTHING_API_KEY") "${extra[@]}" "$HUB$2"
}

# wst NODE ARGS...: the wiki box's own Syncthing CLI, inside its container.
wst() {
  local node=$1; shift
  run_on "$node" pct exec "$CTID" -- docker compose --project-directory /opt/wiki -f /opt/wiki/compose.yaml \
    exec -T syncthing env -u STGUIADDRESS syncthing cli --home /var/syncthing/config "$@"
}

main "$@"
