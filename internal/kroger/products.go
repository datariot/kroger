package kroger

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"strconv"
)

// Product is a simplified Kroger product returned to callers. Price and
// availability are location-specific and only present when a location_id was
// supplied.
//
// Pricing fields: RegularPrice is the regular shelf price. PromoPrice is the
// current straightforward shelf/loyalty sale price at that location, set only
// when the feed reports one (nil = not on promo, which is distinct from $0).
// OnSale is true when there is a promo strictly below regular. Savings is the
// per-unit dollars off when on sale. These reflect only simple shelf promos —
// NOT clip-required digital coupons or multi-buy mechanics (BOGO, B3G3), which
// resolve at checkout and are not in the product feed.
type Product struct {
	ProductID   string   `json:"product_id"`
	UPC         string   `json:"upc,omitempty"`
	Brand       string   `json:"brand,omitempty"`
	Description string   `json:"description"`
	Size        string   `json:"size,omitempty"`
	Categories  []string `json:"categories,omitempty"`

	RegularPrice float64  `json:"regular_price,omitempty"`
	PromoPrice   *float64 `json:"promo_price,omitempty"`
	OnSale       bool     `json:"on_sale"`
	Savings      *float64 `json:"savings,omitempty"`
	StockLevel   string   `json:"stock_level,omitempty"`

	Fulfillment []string `json:"fulfillment,omitempty"`
}

// SearchProductsParams holds optional filters for SearchProducts.
type SearchProductsParams struct {
	Brand       string
	Limit       int
	Fulfillment string // e.g. "csp" (in-store), "delivery", "curbside", "ship"
}

// SearchProducts searches the catalog for a term, scoped to a location for
// price/availability. Uses the app (client_credentials) token.
func (c *Client) SearchProducts(ctx context.Context, query, locationID string, p SearchProductsParams) ([]Product, error) {
	if query == "" {
		return nil, fmt.Errorf("query is required")
	}
	q := url.Values{}
	q.Set("filter.term", query)
	if locationID != "" {
		q.Set("filter.locationId", locationID)
	}
	if p.Brand != "" {
		q.Set("filter.brand", p.Brand)
	}
	if p.Fulfillment != "" {
		q.Set("filter.fulfillment", p.Fulfillment)
	}
	if p.Limit > 0 {
		q.Set("filter.limit", strconv.Itoa(p.Limit))
	}

	var resp productsResponse
	if err := doJSON(ctx, c.appClient(ctx), "GET", c.baseURL+"/v1/products", q, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Product, 0, len(resp.Data))
	for _, pr := range resp.Data {
		out = append(out, toProduct(pr))
	}
	return out, nil
}

// GetProductDetails fetches a single product by id, scoped to a location for
// price/availability. Uses the app (client_credentials) token.
func (c *Client) GetProductDetails(ctx context.Context, productID, locationID string) (Product, error) {
	if productID == "" {
		return Product{}, fmt.Errorf("product_id is required")
	}
	q := url.Values{}
	if locationID != "" {
		q.Set("filter.locationId", locationID)
	}
	var resp productResponse
	if err := doJSON(ctx, c.appClient(ctx), "GET", c.baseURL+"/v1/products/"+url.PathEscape(productID), q, nil, &resp); err != nil {
		return Product{}, err
	}
	return toProduct(resp.Data), nil
}

func toProduct(p product) Product {
	out := Product{
		ProductID:   p.ProductID,
		UPC:         p.UPC,
		Brand:       p.Brand,
		Description: p.Description,
		Categories:  p.Categories,
	}
	if len(p.Items) > 0 {
		it := p.Items[0]
		out.Size = it.Size
		if it.Price != nil {
			out.RegularPrice = it.Price.Regular
			// A promo of 0 / negative / absent means "not on promo" — surface
			// PromoPrice only when the feed reports a real promo value, so a
			// missing promo (nil) is distinguishable from a genuine price.
			if promo := it.Price.Promo; promo > 0 {
				p := promo
				out.PromoPrice = &p
				// On sale only when the promo is strictly below regular; a promo
				// equal to or above regular is not a markdown.
				if out.RegularPrice > 0 && promo < out.RegularPrice {
					out.OnSale = true
					s := math.Round((out.RegularPrice-promo)*100) / 100 // cents, no float noise
					out.Savings = &s
				}
			}
		}
		if it.Inventory != nil {
			out.StockLevel = it.Inventory.StockLevel
		}
		if it.Fulfillment != nil {
			if it.Fulfillment.InStore {
				out.Fulfillment = append(out.Fulfillment, "in_store")
			}
			if it.Fulfillment.Curbside {
				out.Fulfillment = append(out.Fulfillment, "curbside")
			}
			if it.Fulfillment.Delivery {
				out.Fulfillment = append(out.Fulfillment, "delivery")
			}
			if it.Fulfillment.ShipToHome {
				out.Fulfillment = append(out.Fulfillment, "ship_to_home")
			}
		}
	}
	return out
}
