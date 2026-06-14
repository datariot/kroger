package kroger

import "github.com/datariot/kroger-mcp/internal/kroger/mockcart"

// Mock cart mode lets meal-planning and shopping workflows be tested without a
// real cart write. These methods delegate to the mockcart package, rooted at the
// same directory as the token store. Mode is read per request, so toggling is
// dynamic — no restart, no rebuild.

// MockConfig reports the current mock configuration and whether mock mode is on.
func (c *Client) MockConfig() (mockcart.Config, bool) {
	return mockcart.Mode(c.store.Dir())
}

// SetMockMode enables or disables mock cart mode and persists any FailUPCs.
func (c *Client) SetMockMode(cfg mockcart.Config) error {
	return mockcart.SetMode(c.store.Dir(), cfg)
}

// MockCart returns the recorded fake cart.
func (c *Client) MockCart() ([]mockcart.Entry, error) {
	return mockcart.Load(c.store.Dir())
}

// ClearMockCart empties the fake cart.
func (c *Client) ClearMockCart() error {
	return mockcart.Clear(c.store.Dir())
}
