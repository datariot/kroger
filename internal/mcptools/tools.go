// Package mcptools maps MCP tool calls to the Kroger client. Each tool uses
// typed input/output structs; the MCP SDK infers JSON Schema from their
// json/jsonschema struct tags.
//
// Tool surface (deliberately complete and bounded):
//   - find_stores, search_products, get_product_details  (app token, read-only)
//   - start_auth, complete_auth, auth_status             (PKCE user auth)
//   - add_to_cart                                        (user token, write-only)
//   - set_mock_mode, mock_cart, clear_mock_cart          (local test cart)
//
// There is intentionally no view_cart, checkout, order-placement, or
// order-history tool for the REAL cart: the public Kroger API exposes none of
// those, and the user completes checkout in the Kroger app. The mock_cart tool
// reads only the local fake cart used in mock mode, never the real one.
package mcptools

import (
	"context"
	"fmt"

	"github.com/datariot/kroger-mcp/internal/kroger"
	"github.com/datariot/kroger-mcp/internal/kroger/mockcart"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Register adds every Kroger tool to the server.
func Register(server *mcp.Server, client *kroger.Client) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "find_stores",
		Description: "Find Kroger (and Kroger-banner, e.g. King Soopers) stores near a ZIP code. " +
			"Returns store location_id values to pass to product and cart tools.",
	}, findStores(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "search_products",
		Description: "Search Kroger products at a specific store. Provide a location_id (from find_stores) " +
			"to get price and availability. Returns product_id values to pass to get_product_details and add_to_cart.",
	}, searchProducts(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_product_details",
		Description: "Get fuller detail for one product at a specific store, including price and stock level.",
	}, getProductDetails(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "start_auth",
		Description: "Begin Kroger sign-in. Returns a URL the user opens in their browser to log in on Kroger's " +
			"own site and authorize cart access. No password is ever handled here. After authorizing, the user " +
			"copies the full redirect URL and passes it to complete_auth.",
	}, startAuth(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "complete_auth",
		Description: "Finish Kroger sign-in by passing the full redirect URL the user was sent to after authorizing. " +
			"Verifies state, exchanges the code (PKCE), and stores the user token.",
	}, completeAuth(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "auth_status",
		Description: "Report whether a valid Kroger user token (or refresh token) exists. Reveals no secrets.",
	}, authStatus(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "add_to_cart",
		Description: "Add an item to the authenticated user's Kroger cart (write-only). Requires prior sign-in via " +
			"start_auth/complete_auth. The user completes checkout in the Kroger app; there is no checkout tool. " +
			"When mock cart mode is on (see set_mock_mode), the add is recorded to a local test cart instead and " +
			"no real Kroger write happens.",
	}, addToCart(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "set_mock_mode",
		Description: "Toggle mock cart mode for testing meal-planning and shopping workflows. When enabled, add_to_cart " +
			"records to a local fake cart instead of writing to Kroger (reads still hit the real API). The switch is " +
			"dynamic — it takes effect on the next add_to_cart call with no restart. Optionally set fail_upcs to make " +
			"specific products fail on add, to exercise exception handling.",
	}, setMockMode(client))

	mcp.AddTool(server, &mcp.Tool{
		Name: "mock_cart",
		Description: "Inspect the local fake cart used in mock mode: whether mock mode is on, any configured fail_upcs, " +
			"and the items recorded so far. This is a test-only view; the real Kroger API has no cart-read endpoint.",
	}, mockCart(client))

	mcp.AddTool(server, &mcp.Tool{
		Name:        "clear_mock_cart",
		Description: "Empty the local fake cart used in mock mode. Does not affect the real Kroger cart.",
	}, clearMockCart(client))
}

// --- find_stores ---

type findStoresInput struct {
	ZipCode string `json:"zip_code" jsonschema:"5-digit US ZIP code to search near"`
	Radius  int    `json:"radius,omitempty" jsonschema:"search radius in miles (optional, default Kroger value)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"maximum number of stores to return (optional)"`
}

type findStoresOutput struct {
	Stores []kroger.Store `json:"stores"`
}

func findStores(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, findStoresInput) (*mcp.CallToolResult, findStoresOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in findStoresInput) (*mcp.CallToolResult, findStoresOutput, error) {
		if in.ZipCode == "" {
			return nil, findStoresOutput{}, fmt.Errorf("zip_code is required")
		}
		stores, err := c.FindStores(ctx, in.ZipCode, in.Radius, in.Limit)
		if err != nil {
			return nil, findStoresOutput{}, err
		}
		return nil, findStoresOutput{Stores: stores}, nil
	}
}

// --- search_products ---

type searchProductsInput struct {
	Query       string `json:"query" jsonschema:"search terms, e.g. 'organic whole milk'"`
	LocationID  string `json:"location_id" jsonschema:"store location_id from find_stores; needed for price and availability"`
	Brand       string `json:"brand,omitempty" jsonschema:"filter to a brand (optional)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"maximum number of products to return (optional)"`
	Fulfillment string `json:"fulfillment,omitempty" jsonschema:"filter by fulfillment: csp (in-store), delivery, curbside, or ship (optional)"`
}

type searchProductsOutput struct {
	Products []kroger.Product `json:"products"`
}

func searchProducts(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, searchProductsInput) (*mcp.CallToolResult, searchProductsOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in searchProductsInput) (*mcp.CallToolResult, searchProductsOutput, error) {
		products, err := c.SearchProducts(ctx, in.Query, in.LocationID, kroger.SearchProductsParams{
			Brand:       in.Brand,
			Limit:       in.Limit,
			Fulfillment: in.Fulfillment,
		})
		if err != nil {
			return nil, searchProductsOutput{}, err
		}
		return nil, searchProductsOutput{Products: products}, nil
	}
}

// --- get_product_details ---

type getProductDetailsInput struct {
	ProductID  string `json:"product_id" jsonschema:"product_id from search_products"`
	LocationID string `json:"location_id" jsonschema:"store location_id for price and availability"`
}

type getProductDetailsOutput struct {
	Product kroger.Product `json:"product"`
}

func getProductDetails(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, getProductDetailsInput) (*mcp.CallToolResult, getProductDetailsOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in getProductDetailsInput) (*mcp.CallToolResult, getProductDetailsOutput, error) {
		p, err := c.GetProductDetails(ctx, in.ProductID, in.LocationID)
		if err != nil {
			return nil, getProductDetailsOutput{}, err
		}
		return nil, getProductDetailsOutput{Product: p}, nil
	}
}

// --- start_auth ---

type startAuthInput struct{}

type startAuthOutput struct {
	AuthorizeURL string `json:"authorize_url"`
	Instructions string `json:"instructions"`
}

func startAuth(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, startAuthInput) (*mcp.CallToolResult, startAuthOutput, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ startAuthInput) (*mcp.CallToolResult, startAuthOutput, error) {
		authURL, err := c.StartAuth()
		if err != nil {
			return nil, startAuthOutput{}, err
		}
		return nil, startAuthOutput{
			AuthorizeURL: authURL,
			Instructions: "Open this URL in a browser, sign in to Kroger, and authorize access. " +
				"After authorizing you'll be redirected (the page may not load — that's fine). " +
				"Copy the full address bar URL and pass it to complete_auth.",
		}, nil
	}
}

// --- complete_auth ---

type completeAuthInput struct {
	RedirectURL string `json:"redirect_url" jsonschema:"the full URL you were redirected to after authorizing, including ?code=...&state=..."`
}

type completeAuthOutput struct {
	Status string `json:"status"`
}

func completeAuth(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, completeAuthInput) (*mcp.CallToolResult, completeAuthOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in completeAuthInput) (*mcp.CallToolResult, completeAuthOutput, error) {
		if in.RedirectURL == "" {
			return nil, completeAuthOutput{}, fmt.Errorf("redirect_url is required")
		}
		if err := c.CompleteAuth(ctx, in.RedirectURL); err != nil {
			return nil, completeAuthOutput{}, err
		}
		return nil, completeAuthOutput{Status: "authenticated; you can now add items to your cart"}, nil
	}
}

// --- auth_status ---

type authStatusInput struct{}

func authStatus(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, authStatusInput) (*mcp.CallToolResult, kroger.AuthState, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ authStatusInput) (*mcp.CallToolResult, kroger.AuthState, error) {
		st, err := c.AuthStatus()
		if err != nil {
			return nil, kroger.AuthState{}, err
		}
		return nil, st, nil
	}
}

// --- add_to_cart ---

type addToCartInput struct {
	ProductID string `json:"product_id" jsonschema:"product_id from search_products (used as the cart UPC)"`
	Quantity  int    `json:"quantity" jsonschema:"number of units to add (>= 1)"`
	Modality  string `json:"modality,omitempty" jsonschema:"pickup or delivery (optional, defaults to pickup)"`
}

type addToCartOutput struct {
	Status string `json:"status"`
	Mock   bool   `json:"mock,omitempty" jsonschema:"true when the add was recorded to the local test cart instead of the real Kroger cart"`
}

func addToCart(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, addToCartInput) (*mcp.CallToolResult, addToCartOutput, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in addToCartInput) (*mcp.CallToolResult, addToCartOutput, error) {
		// Capture mode before the call so the status message matches what AddToCart
		// actually did (it reads the same control file).
		_, mock := c.MockConfig()
		if err := c.AddToCart(ctx, in.ProductID, in.Quantity, in.Modality); err != nil {
			return nil, addToCartOutput{}, err
		}
		if mock {
			return nil, addToCartOutput{
				Mock:   true,
				Status: fmt.Sprintf("[MOCK] recorded %d x %s to the local test cart; no real Kroger write occurred", in.Quantity, in.ProductID),
			}, nil
		}
		return nil, addToCartOutput{
			Status: fmt.Sprintf("added %d x %s to your Kroger cart; finish checkout in the Kroger app", in.Quantity, in.ProductID),
		}, nil
	}
}

// --- set_mock_mode ---

type setMockModeInput struct {
	Enabled  bool     `json:"enabled" jsonschema:"true to record cart adds locally (no real Kroger write); false to use the real API"`
	FailUPCs []string `json:"fail_upcs,omitempty" jsonschema:"optional product_ids that add_to_cart should reject, to simulate add failures"`
}

type setMockModeOutput struct {
	Enabled  bool     `json:"enabled"`
	FailUPCs []string `json:"fail_upcs,omitempty"`
	Status   string   `json:"status"`
}

func setMockMode(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, setMockModeInput) (*mcp.CallToolResult, setMockModeOutput, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, in setMockModeInput) (*mcp.CallToolResult, setMockModeOutput, error) {
		if err := c.SetMockMode(mockcart.Config{Enabled: in.Enabled, FailUPCs: in.FailUPCs}); err != nil {
			return nil, setMockModeOutput{}, err
		}
		status := "mock cart mode ON; add_to_cart now records locally and skips real Kroger writes"
		if !in.Enabled {
			status = "mock cart mode OFF; add_to_cart now writes to the real Kroger cart"
		}
		return nil, setMockModeOutput{Enabled: in.Enabled, FailUPCs: in.FailUPCs, Status: status}, nil
	}
}

// --- mock_cart ---

type mockCartInput struct{}

type mockCartOutput struct {
	Enabled  bool             `json:"enabled"`
	FailUPCs []string         `json:"fail_upcs,omitempty"`
	Items    []mockcart.Entry `json:"items"`
}

func mockCart(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, mockCartInput) (*mcp.CallToolResult, mockCartOutput, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ mockCartInput) (*mcp.CallToolResult, mockCartOutput, error) {
		cfg, on := c.MockConfig()
		items, err := c.MockCart()
		if err != nil {
			return nil, mockCartOutput{}, err
		}
		return nil, mockCartOutput{Enabled: on, FailUPCs: cfg.FailUPCs, Items: items}, nil
	}
}

// --- clear_mock_cart ---

type clearMockCartInput struct{}

type clearMockCartOutput struct {
	Status string `json:"status"`
}

func clearMockCart(c *kroger.Client) func(context.Context, *mcp.CallToolRequest, clearMockCartInput) (*mcp.CallToolResult, clearMockCartOutput, error) {
	return func(_ context.Context, _ *mcp.CallToolRequest, _ clearMockCartInput) (*mcp.CallToolResult, clearMockCartOutput, error) {
		if err := c.ClearMockCart(); err != nil {
			return nil, clearMockCartOutput{}, err
		}
		return nil, clearMockCartOutput{Status: "local mock cart cleared"}, nil
	}
}
