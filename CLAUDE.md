# CLAUDE.md — kroger

MCP server (Go, stdio) wrapping the Kroger public developer API. Lets an MCP client search products, look up stores, and add items to a Kroger cart. Checkout is intentionally out of scope — no such endpoint exists in the API.

## Build / Test

```bash
go build -o bin/kroger-mcp ./cmd/kroger-mcp   # build
go test ./...                                  # unit tests (httptest mocks)
go vet ./...                                   # vet
gofmt -l .                                     # format check (should print nothing)
```

No Taskfile. No Docker. No external services required for tests — all HTTP is mocked with `httptest`.

## Project Layout

```
cmd/kroger-mcp/main.go          entry point: wire mcp.Server + tools, serve over stdio
internal/kroger/                Kroger API client (OAuth PKCE, refresh, products, locations, cart)
internal/kroger/tokenstore/     token + pending-auth persistence (0600, atomic writes)
internal/mcptools/              MCP tool handlers: typed I/O → kroger client calls
internal/kroger/mockcart/       local fake cart for mock mode (testing without real writes)
scripts/mock-cart.sh            turn mock mode on/off, inspect the fake cart
```

## Environment Variables

| Var | Required | Notes |
|-----|----------|-------|
| `KROGER_CLIENT_ID` | yes | OAuth client id |
| `KROGER_CLIENT_SECRET` | yes | OAuth client secret |
| `KROGER_REDIRECT_URI` | yes (for cart) | Must match app's registered redirect URI |
| `KROGER_TOKEN_PATH` | no | Token dir; defaults to `~/.local/state/kroger-mcp` |
| `KROGER_API_BASE_URL` | no | Defaults to production `https://api.kroger.com`; set to `https://api-ce.kroger.com` for CE |

Copy `.env.example` → `.env` and fill in credentials. `.env.*` is gitignored (except `.env.example`).

## Two Environments

- **Production** — `developer.kroger.com`, `https://api.kroger.com` (default)
- **Certification (CE)** — `developer-ce.kroger.com`, `https://api-ce.kroger.com`

Credentials are **not interchangeable** between environments. CE quirk: `search_products` with a `location_id` returns a 404 — CE doesn't populate per-store product data.

## MCP Tools

| Tool | Auth needed | Notes |
|------|-------------|-------|
| `find_stores` | app token | No user sign-in required |
| `search_products` | app token | Requires `location_id` from `find_stores` |
| `get_product_details` | app token | |
| `start_auth` | — | Returns Kroger authorize URL |
| `complete_auth` | — | Paste redirect URL; exchanges code (PKCE), stores token |
| `auth_status` | — | Reports whether a valid user token exists |
| `add_to_cart` | user token | Write-only; no cart-read endpoint exists in the API. Records to a local fake cart instead when mock mode is on |
| `set_mock_mode` | — | Toggle mock cart mode (`enabled`, optional `fail_upcs`); takes effect on the next `add_to_cart`, no restart |
| `mock_cart` | — | Read the local fake cart (test-only; not the real cart) |
| `clear_mock_cart` | — | Empty the local fake cart |

## Mock Cart Mode (testing)

Lets meal-planning and shopping workflows be exercised end-to-end **without writing to the real Kroger cart**. Only cart writes are faked — `search_products`, `get_product_details`, and `find_stores` still hit the real read API, so product matching, pricing, and availability stay high-fidelity.

The switch is a **control file** read on every `add_to_cart` call, so it is dynamic — flip it and the next call respects it, no restart and no rebuild (the stdio-MCP analogue of a test header). The file lives in the token-store dir (default `~/.local/state/kroger-mcp`):

```
mock.json       control file; its presence enables mock mode
mock_cart.json  the recorded fake cart (array of {upc, quantity, modality, added_at})
```

### Toggle it: `scripts/mock-cart.sh`

The supported way to turn the mock on/off and inspect it (runs on the machine hosting the MCP — your dev box, or `minis.local` for the live tether loop):

```bash
scripts/mock-cart.sh on                 # add_to_cart now records locally; no real writes
scripts/mock-cart.sh on --fail 0001,0002 # also fail these UPCs on add (exception paths)
scripts/mock-cart.sh status             # is mock on? how many items recorded?
scripts/mock-cart.sh items              # print the recorded fake cart
scripts/mock-cart.sh clear              # empty the recorded fake cart
scripts/mock-cart.sh off                # route add_to_cart back to the REAL Kroger cart
```

It targets the same state dir the MCP uses (honors `KROGER_TOKEN_PATH` / `XDG_STATE_HOME`). Equivalents: the `set_mock_mode` / `mock_cart` / `clear_mock_cart` MCP tools do the same from an MCP client; or edit `mock.json` by hand.

### When Claude should use this (testing meal/shopping workflows)

Before running any test that could reach `add_to_cart` — a tether meal-plan cart-fill, the team-chaos cart-fill skill, or a direct `mcp__kroger__add_to_cart` call — **decide whether a real cart write is wanted**. For a test, it almost never is. So:

1. `scripts/mock-cart.sh on` (add `--fail …` to test exception handling).
2. `scripts/mock-cart.sh status` to confirm it's on and start from a clean count (`clear` if needed).
3. Run the workflow. Tether needs no change — the existing cart-fill skill's `add_to_cart` calls record locally while mock is on.
4. `scripts/mock-cart.sh items` to verify what the workflow staged.
5. `scripts/mock-cart.sh off` when done, so later real use isn't silently mocked.

Leaving mock **on** only risks dropping real adds (safe-ish); leaving it on by accident before a real cart-fill is the failure to avoid — always `off` after testing.

Behavior notes:
- Mock mode **skips the user-token requirement**, so the workflow runs on an unauthenticated machine.
- An empty or unparseable `mock.json` errs toward mock-**on** (never risk a real write); a missing file means live.
- `add_to_cart` output carries `mock: true` and a `[MOCK]` status string when faked, so callers can tell.

## Security Invariants

- Never log client secret, access/refresh tokens, or authorize URLs (carry codes).
- All logs to **stderr** — stdout is reserved for MCP JSON-RPC.
- PKCE (S256) + random `state` verified on callback.
- Token files written atomically at `0600`.
- Only `product.compact` and `cart.basic:write` scopes requested.
- No checkout, payment, or cart-read — not implemented because the API doesn't expose them.

## Dependencies

- `github.com/modelcontextprotocol/go-sdk` — MCP server
- `golang.org/x/oauth2` — OAuth2 token refresh
- No database, no cache, no framework.
