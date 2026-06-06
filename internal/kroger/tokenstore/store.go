// Package tokenstore persists Kroger OAuth tokens and the transient PKCE
// authorization state to a local file with 0600 permissions.
//
// The default location lives under the user's XDG state directory (never inside
// a git repository or synced folder), and can be overridden with KROGER_TOKEN_PATH.
// Nothing in this package ever writes to stdout or logs token material.
package tokenstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/oauth2"
)

const (
	dirPerm     os.FileMode = 0o700
	filePerm    os.FileMode = 0o600
	tokenFile               = "tokens.json"
	pendingFile             = "pending.json"
)

// PendingAuth is the short-lived state created by start_auth and consumed by
// complete_auth: the PKCE verifier and the CSRF state value.
type PendingAuth struct {
	Verifier  string    `json:"verifier"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

// Store reads and writes the user's OAuth token and pending-auth state under a
// single directory.
type Store struct {
	dir string
}

// New returns a Store rooted at the given directory. If dir is empty, the
// default location is resolved via DefaultDir. The directory is created lazily
// on first write with 0700 permissions.
func New(dir string) (*Store, error) {
	if dir == "" {
		d, err := DefaultDir()
		if err != nil {
			return nil, err
		}
		dir = d
	}
	return &Store{dir: dir}, nil
}

// Dir returns the directory backing this store.
func (s *Store) Dir() string { return s.dir }

// DefaultDir resolves the default token directory, preferring KROGER_TOKEN_PATH,
// then $XDG_STATE_HOME/kroger-mcp, then ~/.local/state/kroger-mcp.
func DefaultDir() (string, error) {
	if p := os.Getenv("KROGER_TOKEN_PATH"); p != "" {
		return p, nil
	}
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return filepath.Join(xdg, "kroger-mcp"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "state", "kroger-mcp"), nil
}

func (s *Store) ensureDir() error {
	return os.MkdirAll(s.dir, dirPerm)
}

// writeFileAtomic writes data to name (within the store dir) atomically with
// 0600 permissions, via a temp file + rename so a crash can't leave a partial
// token file readable.
func (s *Store) writeFileAtomic(name string, data []byte) error {
	if err := s.ensureDir(); err != nil {
		return fmt.Errorf("create token dir: %w", err)
	}
	final := filepath.Join(s.dir, name)
	tmp, err := os.CreateTemp(s.dir, name+".tmp-*")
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
	return os.Rename(tmpName, final)
}

// SaveToken persists the user OAuth token.
func (s *Store) SaveToken(tok *oauth2.Token) error {
	if tok == nil {
		return errors.New("nil token")
	}
	data, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFileAtomic(tokenFile, data)
}

// LoadToken returns the persisted user token, or (nil, nil) if none exists yet.
func (s *Store) LoadToken() (*oauth2.Token, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, tokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var tok oauth2.Token
	if err := json.Unmarshal(data, &tok); err != nil {
		return nil, fmt.Errorf("parse stored token: %w", err)
	}
	return &tok, nil
}

// DeleteToken removes any persisted user token. Missing file is not an error.
func (s *Store) DeleteToken() error {
	err := os.Remove(filepath.Join(s.dir, tokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// SavePending persists the transient PKCE/state for an in-flight authorization.
func (s *Store) SavePending(p *PendingAuth) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return s.writeFileAtomic(pendingFile, data)
}

// LoadPending returns the in-flight authorization state, or (nil, nil) if none.
func (s *Store) LoadPending() (*PendingAuth, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, pendingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p PendingAuth
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse pending auth: %w", err)
	}
	return &p, nil
}

// DeletePending removes the in-flight authorization state. Missing file is fine.
func (s *Store) DeletePending() error {
	err := os.Remove(filepath.Join(s.dir, pendingFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
