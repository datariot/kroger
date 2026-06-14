#!/usr/bin/env bash
# mock-cart.sh — turn the Kroger MCP mock cart on/off and inspect it.
#
# Mock mode makes add_to_cart record to a LOCAL fake cart instead of writing to
# the real Kroger cart, so meal-planning and shopping workflows can be tested
# safely. Reads (search/products/stores) still hit the real API. The toggle is a
# control file read on every add_to_cart call, so flipping it takes effect on the
# next call — no MCP restart, no rebuild.
#
# State lives in the same dir the MCP token store uses (KROGER_TOKEN_PATH, else
# $XDG_STATE_HOME/kroger-mcp, else ~/.local/state/kroger-mcp):
#   mock.json       control file ({"enabled":bool,"fail_upcs":[...]})
#   mock_cart.json  recorded fake cart
#
# Usage:
#   scripts/mock-cart.sh on  [--fail UPC[,UPC...]]   enable mock mode (optionally fail these UPCs on add)
#   scripts/mock-cart.sh off                          disable mock mode (route add_to_cart to the real cart)
#   scripts/mock-cart.sh status                       show whether mock mode is on + item count
#   scripts/mock-cart.sh items                        print the recorded fake cart
#   scripts/mock-cart.sh clear                        empty the recorded fake cart (keeps mode as-is)
set -euo pipefail

state_dir() {
  if [ -n "${KROGER_TOKEN_PATH:-}" ]; then echo "$KROGER_TOKEN_PATH"; return; fi
  if [ -n "${XDG_STATE_HOME:-}" ]; then echo "$XDG_STATE_HOME/kroger-mcp"; return; fi
  echo "$HOME/.local/state/kroger-mcp"
}

DIR="$(state_dir)"
CONTROL="$DIR/mock.json"
CART="$DIR/mock_cart.json"

# pretty <file>: jq if present, else python3, else raw cat.
pretty() {
  if command -v jq >/dev/null 2>&1; then jq . "$1"
  elif command -v python3 >/dev/null 2>&1; then python3 -m json.tool "$1"
  else cat "$1"; fi
}

# json_array_from_csv "a,b,c" -> ["a","b","c"]  ('' -> [])
json_array_from_csv() {
  local csv="$1" out="" item
  [ -z "$csv" ] && { echo "[]"; return; }
  IFS=',' read -r -a parts <<<"$csv"
  for item in "${parts[@]}"; do
    item="${item// /}"
    [ -z "$item" ] && continue
    out="$out,\"$item\""
  done
  echo "[${out#,}]"
}

count_items() {
  [ -f "$CART" ] || { echo 0; return; }
  if command -v jq >/dev/null 2>&1; then jq 'length' "$CART"
  elif command -v python3 >/dev/null 2>&1; then python3 -c 'import json,sys;print(len(json.load(open(sys.argv[1]))))' "$CART"
  else grep -c '"upc"' "$CART" || echo 0; fi
}

write_control() {
  local body="$1"
  mkdir -p "$DIR"
  ( umask 077; printf '%s\n' "$body" >"$CONTROL" )
}

cmd="${1:-status}"; shift || true

case "$cmd" in
  on)
    fail_csv=""
    while [ $# -gt 0 ]; do
      case "$1" in
        --fail) fail_csv="${2:-}"; shift 2 ;;
        --fail=*) fail_csv="${1#--fail=}"; shift ;;
        *) echo "unknown option: $1" >&2; exit 2 ;;
      esac
    done
    fails="$(json_array_from_csv "$fail_csv")"
    write_control "{\"enabled\": true, \"fail_upcs\": $fails}"
    echo "mock cart mode ON  -> add_to_cart records locally; no real Kroger writes"
    echo "  control: $CONTROL"
    [ "$fails" != "[]" ] && echo "  fail_upcs: $fails"
    ;;
  off)
    write_control '{"enabled": false}'
    echo "mock cart mode OFF -> add_to_cart writes to the REAL Kroger cart"
    echo "  control: $CONTROL"
    ;;
  status)
    if [ -f "$CONTROL" ]; then
      echo "control file: $CONTROL"
      pretty "$CONTROL" | sed 's/^/  /'
      # Mirror the server's rule: enabled unless explicitly "enabled": false.
      if grep -q '"enabled"[[:space:]]*:[[:space:]]*false' "$CONTROL"; then
        echo "=> mock mode: OFF (real Kroger cart)"
      else
        echo "=> mock mode: ON (local test cart)"
      fi
    else
      echo "no control file ($CONTROL)"
      echo "=> mock mode: OFF (real Kroger cart)"
    fi
    echo "recorded items: $(count_items)  ($CART)"
    ;;
  items)
    if [ -f "$CART" ]; then pretty "$CART"; else echo "(fake cart is empty)"; fi
    ;;
  clear)
    rm -f "$CART"
    echo "cleared recorded fake cart ($CART)"
    ;;
  -h|--help|help)
    sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'
    ;;
  *)
    echo "unknown command: $cmd (try: on|off|status|items|clear)" >&2
    exit 2
    ;;
esac
