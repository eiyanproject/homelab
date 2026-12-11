#!/usr/bin/env bash
# Dev box only (dev/run.sh wiki login): stands in for Cloudflare Access with a
# mock OIDC server inside the box, signs in to Outline once, makes an API key
# and saves it with wiki-sync setkey. Never used on the real box.
set -euo pipefail
NET=wiki_default
if ! grep -qx mock-oidc <<<"$(docker ps --format '{{.Names}}')"; then
  docker rm -f mock-oidc >/dev/null 2>&1 || true
  docker run -d --name mock-oidc --network "$NET" -p 18089:8080 \
    -e JSON_CONFIG='{"interactiveLogin":false,"tokenCallbacks":[{"issuerId":"default","tokenExpiry":3600,"requestMappings":[{"requestParam":"grant_type","match":"*","claims":{"sub":"owner","email":"owner@example.com","email_verified":true,"name":"Dev Owner","preferred_username":"owner"}}]}]}' \
    ghcr.io/navikt/mock-oauth2-server:latest >/dev/null
fi
cat > /etc/wiki/oidc.env <<ENV
OIDC_CLIENT_ID=outline
OIDC_CLIENT_SECRET=dev-secret
OIDC_AUTH_URI=http://localhost:18089/default/authorize
OIDC_TOKEN_URI=http://mock-oidc:8080/default/token
OIDC_USERINFO_URI=http://mock-oidc:8080/default/userinfo
OIDC_USERNAME_CLAIM=preferred_username
OIDC_DISPLAY_NAME=Dev login
OIDC_SCOPES=openid profile email
ENV
chmod 600 /etc/wiki/oidc.env
docker compose --project-directory /opt/wiki -f /opt/wiki/compose.yaml up -d outline >/dev/null
for _ in $(seq 60); do
  curl -fsS -o /dev/null http://localhost:3000/_health && curl -fsS -o /dev/null http://localhost:18089/default/.well-known/openid-configuration && break
  sleep 2
done
jar=$(mktemp)
curl -sS -L -c "$jar" -b "$jar" -o /dev/null -w 'sign-in ended at %{url_effective} (%{http_code})\n' http://localhost:3000/auth/oidc
token=$(awk '$6 == "accessToken" {print $7}' "$jar")
rm -f "$jar"
[ -n "$token" ] || { echo "no Outline session after the sign-in" >&2; exit 1; }
key=$(curl -fsS -X POST http://localhost:3000/api/apiKeys.create -H "Authorization: Bearer $token" \
  -H 'Content-Type: application/json' -d '{"name":"wiki-sync (dev)"}' |
  python3 -c 'import json, sys; print(json.load(sys.stdin)["data"]["value"])')
printf '%s\n' "$key" | /usr/local/bin/wiki-sync setkey
echo "signed in as the dev owner; Outline API key saved for wiki-sync"
