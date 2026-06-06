package kroger

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// Product is a simplified Kroger product returned to callers. Price and
// availability are location-specific and only present when a location_id was
// supplied.
type Product struct {
	ProductID   string   `json:"product_id"`
	UPC         string   `json:"upc,omitempty"`
	Brand       string   `json:"brand,omitempty"`
	Description string   `json:"description"`
	Size        string   `json:"size,omitempty"`
	Categories  []string `json:"categories,omitempty"`

	RegularPrice float64 `json:"regular_price,omitempty"`
	PromoPrice   float64 `json:"promo_price,omitempty"`
	StockLevel   string  `json:"stock_level,omitempty"`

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
			out.PromoPrice = it.Price.Promo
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
