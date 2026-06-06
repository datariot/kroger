package kroger

import (
	"context"
	"net/url"
	"strconv"
)

// Store is a simplified Kroger location returned to callers.
type Store struct {
	LocationID string  `json:"location_id"`
	Chain      string  `json:"chain"`
	Name       string  `json:"name"`
	Phone      string  `json:"phone,omitempty"`
	Address    string  `json:"address"`
	City       string  `json:"city,omitempty"`
	State      string  `json:"state,omitempty"`
	ZipCode    string  `json:"zip_code,omitempty"`
	Latitude   float64 `json:"latitude,omitempty"`
	Longitude  float64 `json:"longitude,omitempty"`
}

// FindStores searches for stores near a zip code. radiusMiles and limit are
// optional (pass 0 to omit). Uses the app (client_credentials) token.
func (c *Client) FindStores(ctx context.Context, zipCode string, radiusMiles, limit int) ([]Store, error) {
	q := url.Values{}
	q.Set("filter.zipCode.near", zipCode)
	if radiusMiles > 0 {
		q.Set("filter.radiusInMiles", strconv.Itoa(radiusMiles))
	}
	if limit > 0 {
		q.Set("filter.limit", strconv.Itoa(limit))
	}

	var resp locationsResponse
	if err := doJSON(ctx, c.appClient(ctx), "GET", c.baseURL+"/v1/locations", q, nil, &resp); err != nil {
		return nil, err
	}

	out := make([]Store, 0, len(resp.Data))
	for _, l := range resp.Data {
		out = append(out, toStore(l))
	}
	return out, nil
}

func toStore(l location) Store {
	s := Store{
		LocationID: l.LocationID,
		Chain:      l.Chain,
		Name:       l.Name,
		Phone:      l.Phone,
		Address:    l.Address.AddressLine1,
		City:       l.Address.City,
		State:      l.Address.State,
		ZipCode:    l.Address.ZipCode,
	}
	if l.Geolocation != nil {
		s.Latitude = l.Geolocation.Latitude
		s.Longitude = l.Geolocation.Longitude
	}
	return s
}
