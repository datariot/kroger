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
| `add_to_cart` | user token | Write-only; no cart-read endpoint exists in the API |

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
