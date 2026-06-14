package kroger

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/datariot/kroger-mcp/internal/kroger/mockcart"
)

// cartAddRequest is the body for PUT /v1/cart/add.
type cartAddRequest struct {
	Items []cartItem `json:"items"`
}

type cartItem struct {
	UPC      string `json:"upc"`
	Quantity int    `json:"quantity"`
	Modality string `json:"modality,omitempty"`
}

// AddToCart adds an item to the authenticated user's Kroger cart. productID is
// the Products API productId, which is the item UPC the cart endpoint expects.
// modality is "pickup" or "delivery" (case-insensitive); empty defaults to
// PICKUP. Requires a user token (cart.basic:write).
//
// The public Kroger Cart API is add/write-only: there is no endpoint to read,
// modify quantities, remove items, or place an order. Checkout is completed by
// the user in the Kroger app. That boundary is enforced by the absence of any
// such method here, not by a flag.
func (c *Client) AddToCart(ctx context.Context, productID string, quantity int, modality string) error {
	if productID == "" {
		return fmt.Errorf("product_id is required")
	}
	if quantity < 1 {
		return fmt.Errorf("quantity must be at least 1")
	}
	mod, err := normalizeModality(modality)
	if err != nil {
		return err
	}

	// Mock mode is decided per call by the control file in the state dir, so the
	// switch is dynamic (no restart/rebuild). When on, record to the local fake
	// cart instead of writing to Kroger, and skip the user-token requirement so
	// the workflow can be exercised on an unauthenticated machine.
	if cfg, on := mockcart.Mode(c.store.Dir()); on {
		c.logger.Info("mock cart mode on; recording add locally (no real Kroger write)",
			"product_id", productID, "quantity", quantity, "modality", mod)
		return mockcart.Record(c.store.Dir(), cfg, mockcart.Entry{
			UPC:      productID,
			Quantity: quantity,
			Modality: mod,
			AddedAt:  time.Now().UTC(),
		})
	}

	client, err := c.userClient(ctx)
	if err != nil {
		return err
	}

	body := cartAddRequest{Items: []cartItem{{
		UPC:      productID,
		Quantity: quantity,
		Modality: mod,
	}}}

	// A successful add returns 204 No Content; doJSON treats any 2xx as success
	// and ignores the (empty) body.
	return doJSON(ctx, client, "PUT", c.baseURL+"/v1/cart/add", nil, body, nil)
}

func normalizeModality(m string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "", "PICKUP":
		return "PICKUP", nil
	case "DELIVERY":
		return "DELIVERY", nil
	default:
		return "", fmt.Errorf("modality must be 'pickup' or 'delivery', got %q", m)
	}
}
