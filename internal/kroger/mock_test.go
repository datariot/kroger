package kroger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/datariot/kroger-mcp/internal/kroger/mockcart"
	"github.com/datariot/kroger-mcp/internal/kroger/tokenstore"
)

// newMockModeClient builds a client whose only HTTP server fails the test if it
// is ever hit, so we can prove mock-mode cart adds never reach the network.
func newMockModeClient(t *testing.T) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("mock mode should not make HTTP calls; got %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	store, err := tokenstore.New(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return New(Config{ClientID: "cid", ClientSecret: "secret", BaseURL: srv.URL}, store)
}

func TestAddToCartMockModeRecordsWithoutAuthOrHTTP(t *testing.T) {
	c := newMockModeClient(t)
	if err := c.SetMockMode(mockcart.Config{Enabled: true}); err != nil {
		t.Fatalf("SetMockMode: %v", err)
	}

	// No user token is stored, yet this must succeed (mock skips the auth path).
	if err := c.AddToCart(context.Background(), "0001111041700", 2, "delivery"); err != nil {
		t.Fatalf("AddToCart (mock): %v", err)
	}

	items, err := c.MockCart()
	if err != nil {
		t.Fatalf("MockCart: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("want 1 recorded item, got %d", len(items))
	}
	it := items[0]
	if it.UPC != "0001111041700" || it.Quantity != 2 || it.Modality != "DELIVERY" {
		t.Errorf("unexpected recorded item: %+v", it)
	}
	if it.AddedAt.IsZero() {
		t.Error("AddedAt should be stamped")
	}
}

func TestAddToCartMockModeFailUPC(t *testing.T) {
	c := newMockModeClient(t)
	if err := c.SetMockMode(mockcart.Config{Enabled: true, FailUPCs: []string{"0001111041700"}}); err != nil {
		t.Fatalf("SetMockMode: %v", err)
	}
	err := c.AddToCart(context.Background(), "0001111041700", 1, "pickup")
	if err == nil {
		t.Fatal("expected simulated add failure for configured fail_upc")
	}
}

func TestAddToCartMockModeValidatesBeforeRecording(t *testing.T) {
	c := newMockModeClient(t)
	if err := c.SetMockMode(mockcart.Config{Enabled: true}); err != nil {
		t.Fatalf("SetMockMode: %v", err)
	}
	// Bad input must be rejected even in mock mode, and nothing recorded.
	if err := c.AddToCart(context.Background(), "", 1, "pickup"); err == nil {
		t.Error("expected error for empty product_id")
	}
	if err := c.AddToCart(context.Background(), "0001", 0, "pickup"); err == nil {
		t.Error("expected error for quantity < 1")
	}
	items, _ := c.MockCart()
	if len(items) != 0 {
		t.Errorf("invalid adds should not be recorded, got %d", len(items))
	}
}
