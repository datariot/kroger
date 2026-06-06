# kroger-mcp

A [Model Context Protocol](https://modelcontextprotocol.io) server, written in Go, that wraps the
official **Kroger public developer API**. It lets an MCP client (Claude Cowork / Claude Desktop,
over local stdio) search Kroger products, look up stores, and add items to your Kroger cart — so you
can build a grocery cart from a weekly shopping list and then **finish checkout yourself in the
Kroger app**.

King Soopers is a Kroger banner, so this works with King Soopers accounts (and City Market, Fred
Meyer, Ralphs, Smith's, etc.).

## What it can and cannot do

| Capability | Supported? | Notes |
|---|---|---|
| Find stores near a ZIP | ✅ | `find_stores` |
| Search products + price/availability | ✅ | `search_products` (needs a `location_id`) |
| Product detail | ✅ | `get_product_details` |
| Sign in (OAuth, no password) | ✅ | `start_auth` → `complete_auth` |
| Add to cart | ✅ (write-only) | `add_to_cart` |
| View / edit / remove cart items | ❌ | **No public read endpoint exists.** Omitted by design, not scraped. |
| Checkout / place order / pay | ❌ | **Not in the API.** You complete checkout in the Kroger app. |
| Order history | ❌ | Not in the API. No scraping fallback. |

These boundaries are **structural**: there is simply no checkout or cart-read code in this server,
because Kroger exposes no such endpoints for personal accounts.

## Tools

**Read-only (app token, `product.compact`):**

- `find_stores(zip_code, radius?, limit?)` → stores with `location_id`, name, address.
- `search_products(query, location_id, brand?, limit?, fulfillment?)` → products with `product_id`,
  description, brand, size, stock level, fulfillment options, and pricing (see below).
- `get_product_details(product_id, location_id)` → fuller detail for one product (same pricing fields).

**Product pricing fields** (present when a `location_id` is supplied):

- `regular_price` — regular shelf price.
- `promo_price` — current sale/loyalty price at that store; **omitted when the item isn't on promo**
  (a missing value is distinct from `$0`).
- `on_sale` — `true` only when there's a promo strictly below `regular_price`.
- `savings` — `regular_price − promo_price` when on sale; omitted otherwise.

> **Caveat:** these reflect only straightforward shelf/loyalty promos. They do **not** capture
> clip-required digital coupons or multi-buy mechanics (BOGO, B3G3, etc.) — those resolve at
> checkout, not in the product feed. Treat `promo_price` as the current simple sale price, not a
> prediction of your final cart total.

**Auth (PKCE user token):**

- `start_auth()` → returns a Kroger authorize URL. You open it, sign in on Kroger's own site, and
  authorize.
- `complete_auth(redirect_url)` → paste the full URL you were redirected to; the server verifies
  `state`, exchanges the code (PKCE), and stores your token.
- `auth_status()` → whether a valid user/refresh token exists (no secrets revealed).

**Cart (user token, `cart.basic:write`):**

- `add_to_cart(product_id, quantity, modality?)` → adds to your Kroger cart. `modality` is `pickup`
  (default) or `delivery`.

## Prerequisites

- Go 1.24+ (developed/tested on 1.26).
- A Kroger developer app (free).

## 1. Register a Kroger developer app

1. Sign in at <https://developer.kroger.com> and create an application.
2. Note the **Client ID** and **Client Secret**.
3. Set a **Redirect URI** on the app — e.g. `http://localhost:9999/callback`. The server does **not**
   run a web listener; you simply copy the redirect URL back into `complete_auth`. The value just has
   to match exactly.
4. Ensure the app is granted the **`product.compact`** and **`cart.basic:write`** scopes (the only
   scopes this server requests).

## 2. Configure

```bash
cp .env.example .env
# edit .env and fill in KROGER_CLIENT_ID / KROGER_CLIENT_SECRET / KROGER_REDIRECT_URI
```

| Env var | Required | Purpose |
|---|---|---|
| `KROGER_CLIENT_ID` | yes | OAuth client id |
| `KROGER_CLIENT_SECRET` | yes | OAuth client secret |
| `KROGER_REDIRECT_URI` | yes (for cart) | Must match the app's registered redirect URI |
| `KROGER_TOKEN_PATH` | no | Token directory. Defaults to `$XDG_STATE_HOME/kroger-mcp` or `~/.local/state/kroger-mcp` |
| `KROGER_API_BASE_URL` | no | Kroger environment. Defaults to production `https://api.kroger.com`. Set to `https://api-ce.kroger.com` for a Certification Environment app |

### Environments: Production vs Certification (CE)

Kroger has two environments, each with its **own portal and its own credentials**:

- **Production** — portal `developer.kroger.com`, API `https://api.kroger.com` (the default).
- **Certification (CE)** — portal `developer-ce.kroger.com`, API `https://api-ce.kroger.com`.

Credentials are **not interchangeable**: a CE Client ID/Secret used against the production host (or
vice versa) returns `401 unauthorized / invalid credentials` — even though the values are correct.
If you registered your app on the CE portal, set `KROGER_API_BASE_URL=https://api-ce.kroger.com`.

Two CE-specific quirks to expect (they do **not** occur in production):

- `find_stores` returns test stores (e.g. a "Test for Fuel Pay" location) alongside real ones.
- `search_products` works for the **catalog** (descriptions, brands, sizes, `product_id`s), but
  passing a `location_id` for price/availability returns `PRODUCT-4109-404 "No location was found"`,
  because CE does not populate per-store product data for the location IDs that `find_stores`
  returns. Price, stock level, and the cart write are fully exercised against a **Production** app.

## 3. Build

```bash
go build -o kroger-mcp ./cmd/kroger-mcp
```

## 4. Register with your MCP client

This server speaks MCP over **stdio**. Add a block like this to your client config (Claude Desktop:
`claude_desktop_config.json`; Cowork: the equivalent MCP servers config):

```json
{
  "mcpServers": {
    "kroger": {
      "command": "/absolute/path/to/kroger-mcp",
      "env": {
        "KROGER_CLIENT_ID": "your-client-id",
        "KROGER_CLIENT_SECRET": "your-client-secret",
        "KROGER_REDIRECT_URI": "http://localhost:9999/callback"
      }
    }
  }
}
```

(You can omit `env` and rely on a `.env`/exported environment instead, depending on how your client
launches the process.)

## 5. The one-time authorize flow

Cart writes need your authorization. The first time you ask to add something:

1. The agent calls **`start_auth`** and gives you a URL.
2. Open it in a browser, sign in to Kroger, and click **Allow**.
3. Kroger redirects you to your redirect URI (the page may fail to load — that's expected; the
   server isn't listening there). **Copy the full URL from the address bar.**
4. Give that URL to the agent, which calls **`complete_auth`** with it.

Your token (with a refresh token) is then stored locally and refreshed automatically. You only
re-authorize if the refresh token expires or is revoked. Check anytime with `auth_status`.

Reads (`find_stores`, `search_products`, `get_product_details`) need **no** user sign-in — they use
an app token derived from your client credentials.

## Typical flow

```
find_stores(zip_code="80202")                      → pick a location_id (e.g. a King Soopers)
search_products(query="organic whole milk",
                location_id="62000123")             → pick a product_id
start_auth() / complete_auth(redirect_url=...)      → one-time sign-in
add_to_cart(product_id="0001111041700", quantity=1) → repeat for each list item
# then open the Kroger app and check out
```

## Development

```bash
go test ./...     # unit tests (httptest mocks: token exchange, PKCE, refresh, reads, cart, errors)
go vet ./...
gofmt -l .        # should print nothing
```

Project layout:

```
cmd/kroger-mcp/main.go          wire mcp.Server + tools, serve over stdio
internal/kroger/                Kroger API client: OAuth (PKCE, refresh), products, locations, cart
internal/kroger/tokenstore/     0600 token + pending-auth persistence, configurable path
internal/mcptools/              MCP tool handlers (typed I/O → kroger client)
```

## SECURITY

- **OAuth only — no password.** The server never sees or stores your Kroger password. You sign in on
  Kroger's own site; the server only exchanges the returned authorization code for tokens.
- **PKCE + state.** The authorization-code flow uses PKCE (S256) and a random `state` value that is
  verified on callback; a mismatch is rejected (CSRF protection).
- **Cart is write-only; checkout is manual.** The server can only *add* items. There is no checkout,
  payment, order-placement, order-history, or cart-read capability — none exists in the Kroger API,
  and none is implemented here. You complete checkout in the Kroger app.
- **Tokens are stored at `0600`** in a directory outside any git repo or synced folder by default,
  written atomically. The path is `.gitignore`d.
- **Nothing secret is ever logged.** Not the client secret, not access/refresh tokens, not authorize
  URLs (which carry codes). OAuth error bodies are truncated and contain no secrets.
- **All logs go to stderr.** stdout is reserved exclusively for the MCP JSON-RPC protocol; a stray
  stdout write would corrupt it. This is audited and smoke-tested.
- **Minimal scopes:** only `product.compact` and `cart.basic:write` are requested.

## License

MIT (or your choice).
