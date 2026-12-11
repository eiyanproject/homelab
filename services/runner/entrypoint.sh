#!/usr/bin/env bash
# Registers one ephemeral runner for REPO, runs one job, exits.
# The registration token (valid ~1 hour, refreshed by the host's
# homelab-runner-token timer) is read from a mounted file. No long-lived
# GitHub credential ever enters this container.
set -euo pipefail

: "${REPO:?REPO (owner/name) is required}"
: "${WORK_DIR:?WORK_DIR is required}"
TOKEN_FILE=${TOKEN_FILE:-/run/runner-token}
[[ -s "$TOKEN_FILE" ]] || { echo "no registration token at $TOKEN_FILE yet - waiting for the host timer" >&2; sleep 30; exit 1; }

# The docker socket belongs to root:docker on the LXC; follow its group id.
if [[ -S /var/run/docker.sock ]]; then
  gid=$(stat -c %g /var/run/docker.sock)
  sudo groupadd -g "$gid" -o dockerhost 2>/dev/null || true
  sudo usermod -aG dockerhost runner
fi

cd /opt/runner
./config.sh --unattended --ephemeral --replace \
  --url "https://github.com/${REPO}" \
  --token "$(cat "$TOKEN_FILE")" \
  --name "${RUNNER_NAME:-$(hostname)}" \
  --labels "self-hosted,linux,x64,homelab" \
  --work "$WORK_DIR"
# No --disableupdate: GitHub stops sending jobs to a runner that falls too far
# behind, so a new release updates in place (bump RUNNER_VERSION to skip that).

# Start the runner with the docker group added above (this shell predates it):
# setpriv --init-groups re-reads /etc/group. Ubuntu has no sg.
if [[ -S /var/run/docker.sock ]]; then
  exec sudo --preserve-env setpriv --reuid=runner --regid=runner --init-groups ./run.sh
fi
exec ./run.sh
