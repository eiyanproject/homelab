# The GitHub Actions runner image for the self-hosted runner LXC (HOME-12).
# One container per job: the runner registers --ephemeral, takes one job, and
# the container is removed (docker run --rm); systemd starts a fresh one.
# The newest Ubuntu LTS, like GitHub's own runners: setup-python and friends
# only ship ready-made builds for Ubuntu. Ansible builds with --pull, so each
# update gets its current patches.
FROM ubuntu:latest

# The nightly CI clean-up never removes an image labelled homelab.keep=1.
LABEL homelab.keep="1"

# Given by Ansible: the newest release and its SHA-256 from GitHub.
ARG RUNNER_VERSION
ARG RUNNER_SHA256

# AGENT_TOOLSDIRECTORY: setup-python's ready-made builds only run from
# /opt/hostedtoolcache, the folder GitHub's own runners use.
ENV DEBIAN_FRONTEND=noninteractive \
    RUNNER_ALLOW_RUNASROOT=0 \
    AGENT_TOOLSDIRECTORY=/opt/hostedtoolcache

# Docker CLI only (the daemon is the LXC's, through the mounted socket), from
# Docker's own repository (Ubuntu has no CLI-only package); its signing key is
# checked against Docker's published fingerprint. Plus what setup-* actions
# and builds commonly need.
RUN test -n "$RUNNER_VERSION" && test -n "$RUNNER_SHA256" \
 && apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends ca-certificates curl gnupg \
 && install -m 0755 -d /etc/apt/keyrings \
 && curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc \
 && gpg --show-keys --with-colons /etc/apt/keyrings/docker.asc \
      | grep -q '^fpr:::::::::9DC858229FC7DD38854AE2D88D81803C0EBFCD88:' \
 && . /etc/os-release \
 && echo "deb [arch=amd64 signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu $VERSION_CODENAME stable" \
      > /etc/apt/sources.list.d/docker.list \
 && apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends \
      git jq unzip zip xz-utils sudo \
      build-essential pkg-config libssl-dev \
      docker-ce-cli docker-buildx-plugin docker-compose-plugin \
      python3 python3-venv \
 && rm -rf /var/lib/apt/lists/*

RUN useradd -m -u 1001 runner \
 && echo 'runner ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/runner \
 && mkdir -p /opt/runner /opt/hostedtoolcache \
 && chown runner:runner /opt/runner /opt/hostedtoolcache

WORKDIR /opt/runner
RUN curl -fsSL -o runner.tgz "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-x64-${RUNNER_VERSION}.tar.gz" \
 && echo "${RUNNER_SHA256}  runner.tgz" | sha256sum -c --quiet - \
 && tar xzf runner.tgz && rm runner.tgz \
 && ./bin/installdependencies.sh >/dev/null \
 && rm -rf /var/lib/apt/lists/* \
 && chown -R runner:runner /opt/runner

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
USER runner
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
