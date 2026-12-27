#!/usr/bin/env bash
# Sets everything up and starts it. Run it again to update.
#   ./setup.sh                                for a client on this machine
#   ./setup.sh https://desktop.example.com    for your other devices too (README.md, "From your phone")
set -euo pipefail
cd "$(dirname "$0")"
[ "$(uname -s)" = Linux ] || { echo "This needs Linux." >&2; exit 1; }
docker compose version >/dev/null 2>&1 && docker info >/dev/null 2>&1 || { echo "This needs Docker with Compose, and your user must be allowed to use it." >&2; exit 1; }

set_env() { sed -i "s|^$1=.*|$1=$2|" .env; }
if [ ! -e .env ]; then
    (umask 077; cp .env.example .env; mkdir -p data/recordings data/state; openssl rand -hex 32 | tr -d '\n' >data/client.key)
    me="my-client:$(sha256sum <data/client.key | cut -d' ' -f1)"
    set_env AOS_DESKTOP_USER "$(id -u):$(id -g)"
    set_env DOCKER_GID "$(stat -c %g /var/run/docker.sock)"
    set_env AOS_DESKTOP_MCP_AGENTS "$me"
    set_env AOS_DESKTOP_MCP_HOSTS "$me"
fi
[ -z "${1:-}" ] || set_env AOS_DESKTOP_PUBLIC_URL "${1%/}"

echo "Building. The first time takes some minutes."
docker compose build -q server machine
docker compose up -d --wait server

[ ! -e data/client.key ] || cat <<EOF

It runs. Add this to your MCP client:

{
  "mcpServers": {
    "desktop": {
      "type": "http",
      "url": "http://127.0.0.1:18091/mcp",
      "headers": { "Authorization": "Bearer $(cat data/client.key)" }
    }
  }
}
EOF
