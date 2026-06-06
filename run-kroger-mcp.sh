#!/usr/bin/env bash
# Launcher for the Kroger MCP server. Sources the prod credentials from
# .env.prod (kept out of any client config) and execs the compiled binary.
# Cowork / Claude Desktop point their MCP "command" at THIS script.
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
set -a
# shellcheck disable=SC1091
. "$HERE/.env.prod"
set +a
exec "$HERE/bin/kroger-mcp"
