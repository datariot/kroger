package kroger

// This file contains the subset of Kroger API response shapes the server reads.
// Only fields the tools surface are modeled; unknown fields are ignored by the
// JSON decoder.

// --- Locations ---

type locationsResponse struct {
	Data []location `json:"data"`
}

type location struct {
	LocationID  string        `json:"locationId"`
	Chain       string        `json:"chain"`
	Name        string        `json:"name"`
	Phone       string        `json:"phone"`
	Address     krogerAddress `json:"address"`
	Geolocation *geolocation  `json:"geolocation,omitempty"`
}

type krogerAddress struct {
	AddressLine1 string `json:"addressLine1"`
	City         string `json:"city"`
	State        string `json:"state"`
	ZipCode      string `json:"zipCode"`
	County       string `json:"county"`
}

type geolocation struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// --- Products ---

type productsResponse struct {
	Data []product `json:"data"`
}

type productResponse struct {
	Data product `json:"data"`
}

type product struct {
	ProductID   string        `json:"productId"`
	UPC         string        `json:"upc"`
	Brand       string        `json:"brand"`
	Description string        `json:"description"`
	Categories  []string      `json:"categories"`
	Items       []productItem `json:"items"`
	Temperature *temperature  `json:"temperature,omitempty"`
}

type productItem struct {
	ItemID      string       `json:"itemId"`
	Size        string       `json:"size"`
	SoldBy      string       `json:"soldBy"`
	Price       *price       `json:"price,omitempty"`
	Fulfillment *fulfillment `json:"fulfillment,omitempty"`
	Inventory   *inventory   `json:"inventory,omitempty"`
}

type price struct {
	Regular        float64 `json:"regular"`
	Promo          float64 `json:"promo"`
	RegularPerUnit float64 `json:"regularPerUnitEstimate"`
	PromoPerUnit   float64 `json:"promoPerUnitEstimate"`
}

type fulfillment struct {
	Curbside   bool `json:"curbside"`
	Delivery   bool `json:"delivery"`
	InStore    bool `json:"inStore"`
	ShipToHome bool `json:"shipToHome"`
}

type inventory struct {
	StockLevel string `json:"stockLevel"`
}

type temperature struct {
	Indicator     string `json:"indicator"`
	HeatSensitive bool   `json:"heatSensitive"`
}
