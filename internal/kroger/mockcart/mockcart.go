// Package mockcart implements a dynamically-toggled, write-only fake Kroger cart
// used to exercise meal-planning and shopping workflows without performing a real
// cart write against the Kroger API.
//
// Only cart writes are faked. Read-only calls (search_products, get_product_details,
// find_stores) still hit the real Kroger API so product matching, pricing, and
// availability stay high-fidelity. The only thing intercepted is add_to_cart.
//
// Mode is decided per request by the presence of a control file in the same
// directory the token store uses (default ~/.local/state/kroger-mcp):
//
//	mock.json      -> control file; its presence enables mock mode
//	mock_cart.json -> the recorded fake cart (an array of entries)
//
// Because the control file is read on every add_to_cart call, the switch is
// dynamic: create or edit mock.json and the very next call respects it — no
// process restart and no rebuild. This is the stdio-MCP analogue of flipping a
// test header.
package mockcart

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	controlFile = "mock.json"
	cartFile    = "mock_cart.json"

	dirPerm  os.FileMode = 0o700
	filePerm os.FileMode = 0o600
)

// Config is the parsed control file. It controls whether mock mode is on and lets
// a test deterministically simulate add failures.
type Config struct {
	// Enabled reports whether mock mode is on. When the control file exists but
	// omits the key, mock mode defaults to on — creating the file is itself the
	// opt-in. Set "enabled": false to keep the file (and FailUPCs) around while
	// routing writes back to the real API.
	Enabled bool `json:"enabled"`

	// FailUPCs lists product_ids (UPCs) that add_to_cart should reject with an
	// error instead of recording, so the cart-fill exception/abort paths can be
	// exercised without depending on real Kroger inventory.
	FailUPCs []string `json:"fail_upcs,omitempty"`
}

// Entry is one recorded add to the fake cart.
type Entry struct {
	UPC      string    `json:"upc"`
	Quantity int       `json:"quantity"`
	Modality string    `json:"modality"`
	AddedAt  time.Time `json:"added_at"`
}

// fileConfig mirrors Config but uses a pointer for Enabled so an absent key can be
// distinguished from an explicit false (absent => default on).
type fileConfig struct {
	Enabled  *bool    `json:"enabled"`
	FailUPCs []string `json:"fail_upcs"`
}

func controlPath(dir string) string { return filepath.Join(dir, controlFile) }
func cartPath(dir string) string    { return filepath.Join(dir, cartFile) }

// Mode reports the current mock configuration and whether mock mode is on. It is
// safe to call on every request; a missing control file means mock mode is off
// (and the real API is used).
//
// Failure bias: if the control file exists but cannot be parsed, mock mode is
// treated as ON. Someone created the file intending to mock, and the safer
// failure for a test toggle is to NOT touch the real cart.
func Mode(dir string) (Config, bool) {
	data, err := os.ReadFile(controlPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false
	}
	if err != nil {
		// Unreadable control file: err toward mock-on (don't risk a real write).
		return Config{Enabled: true}, true
	}
	if strings.TrimSpace(string(data)) == "" {
		// Empty file (e.g. `touch mock.json`) is a valid opt-in.
		return Config{Enabled: true}, true
	}
	var fc fileConfig
	if err := json.Unmarshal(data, &fc); err != nil {
		return Config{Enabled: true}, true
	}
	enabled := true
	if fc.Enabled != nil {
		enabled = *fc.Enabled
	}
	return Config{Enabled: enabled, FailUPCs: fc.FailUPCs}, enabled
}

// SetMode writes the control file, enabling or disabling mock mode and persisting
// any FailUPCs. Disabling keeps the file (with "enabled": false) so the config is
// preserved; use a missing file to mean "default real API".
func SetMode(dir string, cfg Config) error {
	enabled := cfg.Enabled
	out := fileConfig{Enabled: &enabled, FailUPCs: cfg.FailUPCs}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(controlPath(dir), data)
}

// Record appends one add to the fake cart. It returns an error if the UPC is in
// the configured FailUPCs list, simulating an add that the real API would reject.
func Record(dir string, cfg Config, e Entry) error {
	for _, bad := range cfg.FailUPCs {
		if bad == e.UPC {
			return fmt.Errorf("mock: simulated add failure for product %s (configured in fail_upcs)", e.UPC)
		}
	}
	entries, err := Load(dir)
	if err != nil {
		return err
	}
	entries = append(entries, e)
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(cartPath(dir), data)
}

// Load returns the recorded fake cart, or an empty slice if none exists yet.
func Load(dir string) ([]Entry, error) {
	data, err := os.ReadFile(cartPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []Entry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse mock cart: %w", err)
	}
	return entries, nil
}

// Clear empties the fake cart. A missing cart file is not an error.
func Clear(dir string) error {
	err := os.Remove(cartPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// writeFileAtomic writes data via a temp file + rename so a crash can't leave a
// partially written file. The mock files are not secret, but they live alongside
// the token store, so we keep matching 0600/0700 permissions.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename
	if err := tmp.Chmod(filePerm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
