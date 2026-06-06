package tokenstore

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestTokenRoundTripAndPerms(t *testing.T) {
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	want := &oauth2.Token{
		AccessToken:  "access-abc",
		RefreshToken: "refresh-xyz",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(time.Hour).Truncate(time.Second),
	}
	if err := store.SaveToken(want); err != nil {
		t.Fatalf("SaveToken: %v", err)
	}

	// File must be 0600.
	info, err := os.Stat(filepath.Join(dir, tokenFile))
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("token file perms = %o, want 600", perm)
	}

	got, err := store.LoadToken()
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if got == nil {
		t.Fatal("LoadToken returned nil after save")
	}
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken {
		t.Errorf("round-trip mismatch: got %+v want %+v", got, want)
	}
}

func TestLoadTokenMissingIsNil(t *testing.T) {
	store, _ := New(t.TempDir())
	tok, err := store.LoadToken()
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if tok != nil {
		t.Errorf("expected nil token, got %+v", tok)
	}
}

func TestPendingRoundTripAndDelete(t *testing.T) {
	store, _ := New(t.TempDir())
	p := &PendingAuth{Verifier: "v123", State: "s456", CreatedAt: time.Now().Truncate(time.Second)}
	if err := store.SavePending(p); err != nil {
		t.Fatalf("SavePending: %v", err)
	}
	got, err := store.LoadPending()
	if err != nil || got == nil {
		t.Fatalf("LoadPending: %v (got %v)", err, got)
	}
	if got.Verifier != "v123" || got.State != "s456" {
		t.Errorf("pending mismatch: %+v", got)
	}
	if err := store.DeletePending(); err != nil {
		t.Fatalf("DeletePending: %v", err)
	}
	got, err = store.LoadPending()
	if err != nil {
		t.Fatalf("LoadPending after delete: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil pending after delete, got %+v", got)
	}
}

func TestDefaultDirPrefersTokenPathEnv(t *testing.T) {
	t.Setenv("KROGER_TOKEN_PATH", "/tmp/explicit-kroger")
	d, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	if d != "/tmp/explicit-kroger" {
		t.Errorf("DefaultDir = %q, want /tmp/explicit-kroger", d)
	}
}

func TestDefaultDirUsesXDGState(t *testing.T) {
	t.Setenv("KROGER_TOKEN_PATH", "")
	t.Setenv("XDG_STATE_HOME", "/tmp/xdgstate")
	d, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir: %v", err)
	}
	if d != filepath.Join("/tmp/xdgstate", "kroger-mcp") {
		t.Errorf("DefaultDir = %q", d)
	}
}
