# The GitHub Actions runner image for the self-hosted runner LXC (HOME-12).
# One container per job: the runner registers --ephemeral, takes one job, and
# the container is removed (docker run --rm); systemd starts a fresh one.
FROM debian:trixie-slim

# The nightly CI clean-up never removes an image labelled homelab.keep=1.
LABEL homelab.keep="1"

ARG RUNNER_VERSION=2.338.2
ARG RUNNER_SHA256=baebf204307bac6193480852732f0aba2ae97b6c5597c244f4d5558390147c40

ENV DEBIAN_FRONTEND=noninteractive \
    RUNNER_ALLOW_RUNASROOT=0

# Docker CLI only (the daemon is the LXC's, through the mounted socket), and
# what setup-* actions and builds commonly need.
RUN apt-get update -qq \
 && apt-get install -y -qq --no-install-recommends \
      ca-certificates curl git jq unzip zip xz-utils sudo \
      build-essential pkg-config libssl-dev \
      docker-cli docker-buildx docker-compose \
      python3 python3-venv \
 && rm -rf /var/lib/apt/lists/*

RUN useradd -m -u 1001 runner \
 && echo 'runner ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/runner \
 && mkdir -p /opt/runner && chown runner:runner /opt/runner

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
