package kroger

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/datariot/kroger-mcp/internal/kroger/tokenstore"
)

// mockKroger is a configurable stand-in for the Kroger API. It records what it
// saw so tests can assert on grant types, PKCE verifiers, bearer tokens, etc.
type mockKroger struct {
	t      *testing.T
	server *httptest.Server

	// captured
	lastGrant      string
	lastVerifier   string
	lastBasicUser  string
	lastCartBody   string
	lastCartBearer string

	// canned token to return for the next code exchange / refresh
	userAccess  string
	userRefresh string
}

func newMockKroger(t *testing.T) *mockKroger {
	m := &mockKroger{t: t, userAccess: "user-access-1", userRefresh: "refresh-1"}
	mux := http.NewServeMux()

	mux.HandleFunc("/v1/connect/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		// Kroger uses HTTP Basic auth for the client credentials.
		if u, _, ok := r.BasicAuth(); ok {
			m.lastBasicUser = u
		} else {
			t.Errorf("token request missing Basic auth")
		}
		_ = r.ParseForm()
		grant := r.Form.Get("grant_type")
		m.lastGrant = grant

		w.Header().Set("Content-Type", "application/json")
		switch grant {
		case "client_credentials":
			writeJSON(w, map[string]any{
				"access_token": "app-token-1", "token_type": "bearer", "expires_in": 1800,
			})
		case "authorization_code":
			m.lastVerifier = r.Form.Get("code_verifier")
			writeJSON(w, map[string]any{
				"access_token": m.userAccess, "token_type": "bearer", "expires_in": 1800,
				"refresh_token": m.userRefresh,
			})
		case "refresh_token":
			writeJSON(w, map[string]any{
				"access_token": "user-access-2", "token_type": "bearer", "expires_in": 1800,
				"refresh_token": "refresh-2",
			})
		default:
			http.Error(w, "bad grant", http.StatusBadRequest)
		}
	})

	mux.HandleFunc("/v1/locations", func(w http.ResponseWriter, r *http.Request) {
		assertBearer(t, r, "app-token-1")
		writeJSON(w, map[string]any{"data": []map[string]any{{
			"locationId": "62000123", "chain": "KINGSOOPERS", "name": "King Soopers #1",
			"address": map[string]any{"addressLine1": "123 Main St", "city": "Denver", "state": "CO", "zipCode": "80202"},
		}}})
	})

	mux.HandleFunc("/v1/products", func(w http.ResponseWriter, r *http.Request) {
		assertBearer(t, r, "app-token-1")
		writeJSON(w, map[string]any{"data": []map[string]any{
			{
				// On sale: promo (3.99) below regular (4.49).
				"productId": "0001111041700", "upc": "0001111041700", "brand": "Simple Truth",
				"description": "Organic Whole Milk", "items": []map[string]any{{
					"size": "64 fl oz", "price": map[string]any{"regular": 4.49, "promo": 3.99},
					"inventory":   map[string]any{"stockLevel": "HIGH"},
					"fulfillment": map[string]any{"inStore": true, "delivery": true},
				}},
			},
			{
				// Not on sale: promo == 0 (the common "no promo" feed value).
				"productId": "0002222042900", "upc": "0002222042900", "brand": "Kroger",
				"description": "Whole Milk", "items": []map[string]any{{
					"size": "1 gal", "price": map[string]any{"regular": 2.99, "promo": 0},
					"inventory": map[string]any{"stockLevel": "HIGH"},
				}},
			},
		}})
	})

	mux.HandleFunc("/v1/products/", func(w http.ResponseWriter, r *http.Request) {
		assertBearer(t, r, "app-token-1")
		id := strings.TrimPrefix(r.URL.Path, "/v1/products/")
		// Details path also carries pricing: this item is on sale (4.69 -> 3.49).
		writeJSON(w, map[string]any{"data": map[string]any{
			"productId": id, "description": "Organic Whole Milk", "brand": "Simple Truth",
			"items": []map[string]any{{
				"size": "64 fl oz", "price": map[string]any{"regular": 4.69, "promo": 3.49},
				"inventory": map[string]any{"stockLevel": "HIGH"},
			}},
		}})
	})

	mux.HandleFunc("/v1/cart/add", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("cart method = %s, want PUT", r.Method)
		}
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			m.lastCartBearer = strings.TrimPrefix(h, "Bearer ")
		}
		body, _ := io.ReadAll(r.Body)
		m.lastCartBody = string(body)
		w.WriteHeader(http.StatusNoContent) // Kroger returns 204
	})

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func writeJSON(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func assertBearer(t *testing.T, r *http.Request, want string) {
	t.Helper()
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got != want {
		t.Errorf("%s bearer = %q, want %q", r.URL.Path, got, want)
	}
}

func newTestClient(t *testing.T, m *mockKroger) (*Client, *tokenstore.Store) {
	store, err := tokenstore.New(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	c := New(Config{
		ClientID:     "cid",
		ClientSecret: "secret",
		RedirectURI:  "http://localhost:9999/callback",
		BaseURL:      m.server.URL,
	}, store)
	return c, store
}

func TestPKCEAuthFlowEndToEnd(t *testing.T) {
	m := newMockKroger(t)
	c, store := newTestClient(t, m)
	ctx := context.Background()

	authURL, err := c.StartAuth()
	if err != nil {
		t.Fatalf("StartAuth: %v", err)
	}
	au, _ := url.Parse(authURL)
	q := au.Query()

	if q.Get("code_challenge_method") != "S256" {
		t.Errorf("code_challenge_method = %q, want S256", q.Get("code_challenge_method"))
	}
	challenge := q.Get("code_challenge")
	if challenge == "" {
		t.Fatal("missing code_challenge in authorize URL")
	}
	state := q.Get("state")
	if state == "" {
		t.Fatal("missing state in authorize URL")
	}
	if got := strings.Join(au.Query()["scope"], " "); !strings.Contains(q.Get("scope"), "cart.basic:write") {
		t.Errorf("scope = %q, want to include cart.basic:write", got)
	}

	// Pending state should be persisted.
	pending, _ := store.LoadPending()
	if pending == nil || pending.State != state {
		t.Fatalf("pending not persisted with matching state")
	}

	// Simulate Kroger redirecting back with the same state.
	redirect := "http://localhost:9999/callback?code=authcode123&state=" + url.QueryEscape(state)
	if err := c.CompleteAuth(ctx, redirect); err != nil {
		t.Fatalf("CompleteAuth: %v", err)
	}

	// The exchange must have used authorization_code with a PKCE verifier whose
	// S256 hash equals the challenge we sent.
	if m.lastGrant != "authorization_code" {
		t.Errorf("grant = %q, want authorization_code", m.lastGrant)
	}
	if m.lastVerifier == "" {
		t.Fatal("token exchange received no code_verifier (PKCE broken)")
	}
	if s256(m.lastVerifier) != challenge {
		t.Errorf("S256(verifier) != challenge: PKCE mismatch")
	}

	// Token stored, pending cleared.
	tok, _ := store.LoadToken()
	if tok == nil || tok.AccessToken != "user-access-1" {
		t.Errorf("user token not stored correctly: %+v", tok)
	}
	if p, _ := store.LoadPending(); p != nil {
		t.Errorf("pending should be cleared after completion")
	}
}

func TestCompleteAuthRejectsStateMismatch(t *testing.T) {
	m := newMockKroger(t)
	c, store := newTestClient(t, m)

	if _, err := c.StartAuth(); err != nil {
		t.Fatalf("StartAuth: %v", err)
	}
	err := c.CompleteAuth(context.Background(),
		"http://localhost:9999/callback?code=x&state=not-the-right-state")
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("expected state mismatch error, got %v", err)
	}
	// No token should be stored, and a forged attempt clears pending.
	if tok, _ := store.LoadToken(); tok != nil {
		t.Errorf("token should not be stored on state mismatch")
	}
}

func TestCompleteAuthWithoutStartFails(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)
	err := c.CompleteAuth(context.Background(),
		"http://localhost:9999/callback?code=x&state=y")
	if err == nil || !strings.Contains(err.Error(), "no authorization in progress") {
		t.Fatalf("expected no-auth-in-progress error, got %v", err)
	}
}

func TestAuthStatus(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)

	st, err := c.AuthStatus()
	if err != nil {
		t.Fatalf("AuthStatus: %v", err)
	}
	if st.Authenticated {
		t.Errorf("expected unauthenticated before auth")
	}

	// Authenticate then check again.
	_, _ = c.StartAuth()
	p, _ := c.store.LoadPending()
	_ = c.CompleteAuth(context.Background(),
		"http://localhost:9999/callback?code=x&state="+url.QueryEscape(p.State))

	st, _ = c.AuthStatus()
	if !st.Authenticated || !st.HasRefreshToken {
		t.Errorf("expected authenticated with refresh token, got %+v", st)
	}
}

func TestFindStoresUsesAppToken(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)

	stores, err := c.FindStores(context.Background(), "80202", 10, 5)
	if err != nil {
		t.Fatalf("FindStores: %v", err)
	}
	if m.lastGrant != "client_credentials" {
		t.Errorf("expected client_credentials grant, got %q", m.lastGrant)
	}
	if m.lastBasicUser != "cid" {
		t.Errorf("token Basic auth user = %q, want cid", m.lastBasicUser)
	}
	if len(stores) != 1 || stores[0].LocationID != "62000123" {
		t.Fatalf("unexpected stores: %+v", stores)
	}
	if stores[0].Chain != "KINGSOOPERS" {
		t.Errorf("chain = %q", stores[0].Chain)
	}
}

func TestSearchProducts(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)

	products, err := c.SearchProducts(context.Background(), "milk", "62000123", SearchProductsParams{Limit: 5})
	if err != nil {
		t.Fatalf("SearchProducts: %v", err)
	}
	if len(products) != 2 {
		t.Fatalf("want 2 products, got %d", len(products))
	}

	// (a) On-sale item: promo 3.99 < regular 4.49.
	sale := products[0]
	if sale.ProductID != "0001111041700" || sale.RegularPrice != 4.49 || sale.StockLevel != "HIGH" {
		t.Errorf("unexpected on-sale product: %+v", sale)
	}
	if !sale.OnSale {
		t.Errorf("expected on_sale=true for promo 3.99 < regular 4.49")
	}
	if sale.PromoPrice == nil || *sale.PromoPrice != 3.99 {
		t.Errorf("promo_price = %v, want 3.99", sale.PromoPrice)
	}
	if sale.Savings == nil || *sale.Savings != 0.50 {
		t.Errorf("savings = %v, want 0.50", sale.Savings)
	}

	// (b) Not-on-sale item: promo == 0 → no promo, no phantom savings.
	plain := products[1]
	if plain.ProductID != "0002222042900" || plain.RegularPrice != 2.99 {
		t.Errorf("unexpected plain product: %+v", plain)
	}
	if plain.OnSale {
		t.Errorf("expected on_sale=false when promo is 0")
	}
	if plain.PromoPrice != nil {
		t.Errorf("promo_price should be nil when not on promo, got %v", *plain.PromoPrice)
	}
	if plain.Savings != nil {
		t.Errorf("savings should be nil when not on sale, got %v", *plain.Savings)
	}
}

func TestGetProductDetailsPricing(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)

	p, err := c.GetProductDetails(context.Background(), "0001111041700", "62000123")
	if err != nil {
		t.Fatalf("GetProductDetails: %v", err)
	}
	// Details fixture is on sale: 4.69 -> 3.49.
	if p.RegularPrice != 4.69 {
		t.Errorf("regular_price = %v, want 4.69", p.RegularPrice)
	}
	if !p.OnSale {
		t.Errorf("expected on_sale=true on details path")
	}
	if p.PromoPrice == nil || *p.PromoPrice != 3.49 {
		t.Errorf("promo_price = %v, want 3.49", p.PromoPrice)
	}
	if p.Savings == nil || *p.Savings != 1.20 {
		t.Errorf("savings = %v, want 1.20", p.Savings)
	}
}

func TestPromoAtOrAboveRegularIsNotOnSale(t *testing.T) {
	// promo present but >= regular must not count as a sale (no phantom savings).
	got := toProduct(product{
		ProductID:   "x",
		Description: "thing",
		Items:       []productItem{{Price: &price{Regular: 5.00, Promo: 5.00}}},
	})
	if got.OnSale {
		t.Errorf("promo == regular should not be on_sale")
	}
	if got.Savings != nil {
		t.Errorf("no savings expected when promo == regular, got %v", *got.Savings)
	}
	// PromoPrice may still be surfaced (a promo value exists), but it must equal
	// the reported promo, not a markdown.
	if got.PromoPrice == nil || *got.PromoPrice != 5.00 {
		t.Errorf("promo_price = %v, want 5.00", got.PromoPrice)
	}
}

func TestAddToCartRequiresAuth(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)
	err := c.AddToCart(context.Background(), "0001111041700", 2, "pickup")
	if err == nil || !strings.Contains(err.Error(), "not authenticated") {
		t.Fatalf("expected not-authenticated error, got %v", err)
	}
}

func TestAddToCartSendsCorrectBody(t *testing.T) {
	m := newMockKroger(t)
	c, _ := newTestClient(t, m)

	// authenticate
	_, _ = c.StartAuth()
	p, _ := c.store.LoadPending()
	if err := c.CompleteAuth(context.Background(),
		"http://localhost:9999/callback?code=x&state="+url.QueryEscape(p.State)); err != nil {
		t.Fatalf("auth: %v", err)
	}

	if err := c.AddToCart(context.Background(), "0001111041700", 3, "delivery"); err != nil {
		t.Fatalf("AddToCart: %v", err)
	}
	if m.lastCartBearer != "user-access-1" {
		t.Errorf("cart bearer = %q, want user-access-1", m.lastCartBearer)
	}
	var req cartAddRequest
	if err := json.Unmarshal([]byte(m.lastCartBody), &req); err != nil {
		t.Fatalf("cart body not valid JSON: %v (%s)", err, m.lastCartBody)
	}
	if len(req.Items) != 1 {
		t.Fatalf("want 1 item, got %d", len(req.Items))
	}
	it := req.Items[0]
	if it.UPC != "0001111041700" || it.Quantity != 3 || it.Modality != "DELIVERY" {
		t.Errorf("unexpected cart item: %+v", it)
	}
}

func TestModalityValidation(t *testing.T) {
	if _, err := normalizeModality("teleport"); err == nil {
		t.Error("expected error for invalid modality")
	}
	got, err := normalizeModality("")
	if err != nil || got != "PICKUP" {
		t.Errorf("default modality = %q, %v; want PICKUP", got, err)
	}
}

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
