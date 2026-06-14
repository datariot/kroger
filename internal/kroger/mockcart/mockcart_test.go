package mockcart

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestModeOffWhenNoControlFile(t *testing.T) {
	dir := t.TempDir()
	if _, on := Mode(dir); on {
		t.Fatal("mock mode should be off without a control file")
	}
}

func TestModeOnViaSetMode(t *testing.T) {
	dir := t.TempDir()
	if err := SetMode(dir, Config{Enabled: true, FailUPCs: []string{"0001"}}); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	cfg, on := Mode(dir)
	if !on {
		t.Fatal("mock mode should be on after SetMode(enabled=true)")
	}
	if len(cfg.FailUPCs) != 1 || cfg.FailUPCs[0] != "0001" {
		t.Errorf("FailUPCs = %v, want [0001]", cfg.FailUPCs)
	}
}

func TestSetModeFalseKeepsFileButOff(t *testing.T) {
	dir := t.TempDir()
	if err := SetMode(dir, Config{Enabled: false, FailUPCs: []string{"0009"}}); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	cfg, on := Mode(dir)
	if on {
		t.Fatal("mock mode should be off after SetMode(enabled=false)")
	}
	// Config (fail_upcs) is preserved even while off.
	if len(cfg.FailUPCs) != 1 || cfg.FailUPCs[0] != "0009" {
		t.Errorf("FailUPCs = %v, want [0009] preserved", cfg.FailUPCs)
	}
}

func TestEmptyControlFileIsOptIn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(controlPath(dir), nil, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, on := Mode(dir); !on {
		t.Fatal("an empty control file should enable mock mode")
	}
}

func TestUnparseableControlFileErrsToOn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(controlPath(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, on := Mode(dir); !on {
		t.Fatal("an unparseable control file should err toward mock-on (no real write)")
	}
}

func TestRecordAndLoad(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Enabled: true}
	now := time.Now().UTC()
	if err := Record(dir, cfg, Entry{UPC: "0001", Quantity: 2, Modality: "PICKUP", AddedAt: now}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := Record(dir, cfg, Entry{UPC: "0002", Quantity: 1, Modality: "DELIVERY", AddedAt: now}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	items, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %d", len(items))
	}
	if items[0].UPC != "0001" || items[0].Quantity != 2 || items[1].UPC != "0002" {
		t.Errorf("unexpected items: %+v", items)
	}
}

func TestRecordRespectsFailUPCs(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Enabled: true, FailUPCs: []string{"0001"}}
	err := Record(dir, cfg, Entry{UPC: "0001", Quantity: 1, Modality: "PICKUP"})
	if err == nil {
		t.Fatal("expected simulated failure for fail_upc")
	}
	// The failed add must not be recorded.
	items, _ := Load(dir)
	if len(items) != 0 {
		t.Errorf("failed add should not be recorded, got %d items", len(items))
	}
}

func TestClear(t *testing.T) {
	dir := t.TempDir()
	if err := Record(dir, Config{Enabled: true}, Entry{UPC: "0001", Quantity: 1}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := Clear(dir); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	items, _ := Load(dir)
	if len(items) != 0 {
		t.Errorf("cart should be empty after Clear, got %d", len(items))
	}
	// Clearing an already-empty cart is not an error.
	if err := Clear(dir); err != nil {
		t.Errorf("Clear on empty cart should be a no-op, got %v", err)
	}
}

func TestLoadMissingIsEmpty(t *testing.T) {
	dir := t.TempDir()
	items, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("want empty cart, got %d", len(items))
	}
	// Sanity: nothing should have been created on the filesystem.
	if _, err := os.Stat(filepath.Join(dir, cartFile)); !os.IsNotExist(err) {
		t.Errorf("Load should not create the cart file")
	}
}
