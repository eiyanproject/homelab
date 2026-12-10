# Runs the repo's Ansible against the dev box through the Docker socket.
FROM python:3-slim
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends git >/dev/null \
 && rm -rf /var/lib/apt/lists/* \
 && pip install -q --no-cache-dir ansible-core docker requests \
 && git config --global --add safe.directory '*'
COPY requirements.yml /tmp/requirements.yml
RUN ansible-galaxy collection install -r /tmp/requirements.yml >/dev/null
