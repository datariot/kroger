// Package kroger is a thin, typed client for the Kroger public developer API.
//
// It implements both OAuth2 grants the API uses:
//
//   - client_credentials (scope product.compact) for read-only Locations and
//     Products calls, via an app token managed entirely in-process.
//   - authorization_code with PKCE (scopes product.compact cart.basic:write) for
//     cart writes on behalf of a user; the user authorizes on Kroger's own site
//     and we never see their password.
//
// Security invariants this package upholds:
//   - It never writes to stdout (callers run as a stdio MCP server; stdout is the
//     JSON-RPC channel). All diagnostics go through the injected slog.Logger,
//     which the server points at stderr.
//   - It never logs tokens, the client secret, or authorize URLs (which carry
//     codes). Token material lives only in the tokenstore (0600).
package kroger

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/datariot/kroger-mcp/internal/kroger/tokenstore"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

const (
	defaultBaseURL = "https://api.kroger.com"

	tokenPath     = "/v1/connect/oauth2/token"
	authorizePath = "/v1/connect/oauth2/authorize"

	scopeProduct   = "product.compact"
	scopeCartWrite = "cart.basic:write"

	pendingTTL = 15 * time.Minute
)

// ErrNotAuthenticated is returned by user-token operations when no user token is
// stored, or when the stored token's refresh has failed and the user must
// re-run the authorize flow.
var ErrNotAuthenticated = errors.New("not authenticated: run start_auth then complete_auth")

// Config holds the static configuration for a Client.
type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string

	// BaseURL overrides the Kroger API base (used by tests). Defaults to
	// https://api.kroger.com.
	BaseURL string

	// HTTPClient overrides the underlying transport (used by tests).
	HTTPClient *http.Client

	// Logger receives diagnostics. Must not write to stdout. Defaults to a
	// discard logger if nil.
	Logger *slog.Logger
}

// Client talks to the Kroger API and manages OAuth state.
type Client struct {
	cfg        Config
	baseURL    string
	httpClient *http.Client
	logger     *slog.Logger
	store      *tokenstore.Store

	appTokenSource oauth2.TokenSource // client_credentials, lazily reused
	userOAuth      *oauth2.Config     // authorization_code + PKCE
}

// New constructs a Client. The store backs user-token and pending-auth
// persistence.
func New(cfg Config, store *tokenstore.Store) *Client {
	base := cfg.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	base = strings.TrimRight(base, "/")

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	endpoint := oauth2.Endpoint{
		AuthURL:   base + authorizePath,
		TokenURL:  base + tokenPath,
		AuthStyle: oauth2.AuthStyleInHeader, // Kroger expects HTTP Basic auth
	}

	c := &Client{
		cfg:        cfg,
		baseURL:    base,
		httpClient: httpClient,
		logger:     logger,
		store:      store,
		userOAuth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURI,
			Endpoint:     endpoint,
			Scopes:       []string{scopeProduct, scopeCartWrite},
		},
	}

	ccfg := &clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     endpoint.TokenURL,
		Scopes:       []string{scopeProduct},
		AuthStyle:    oauth2.AuthStyleInHeader,
	}
	// Bind the configured HTTP client so token fetches use the same transport
	// (and so tests can point at an httptest server).
	ctx := context.WithValue(context.Background(), oauth2.HTTPClient, httpClient)
	c.appTokenSource = ccfg.TokenSource(ctx)

	return c
}

// --- App token (client_credentials) ---

// appClient returns an *http.Client that injects a valid app bearer token,
// fetching/refreshing it as needed. Used for read-only Locations and Products.
func (c *Client) appClient(ctx context.Context) *http.Client {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.httpClient)
	return oauth2.NewClient(ctx, c.appTokenSource)
}

// --- User token (authorization_code + PKCE) ---

// StartAuth generates PKCE + state, persists them, and returns the Kroger
// authorize URL for the user to open. The URL is intentionally not logged.
func (c *Client) StartAuth() (string, error) {
	if c.cfg.RedirectURI == "" {
		return "", errors.New("KROGER_REDIRECT_URI is not set")
	}
	verifier := oauth2.GenerateVerifier()
	state, err := randomState()
	if err != nil {
		return "", err
	}
	if err := c.store.SavePending(&tokenstore.PendingAuth{
		Verifier:  verifier,
		State:     state,
		CreatedAt: time.Now(),
	}); err != nil {
		return "", fmt.Errorf("persist pending auth: %w", err)
	}
	authURL := c.userOAuth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	c.logger.Info("authorization started; awaiting user authorize + redirect paste")
	return authURL, nil
}

// CompleteAuth parses the redirect URL the user pasted back, verifies state
// (CSRF), exchanges the code with the PKCE verifier, and stores the token.
func (c *Client) CompleteAuth(ctx context.Context, redirectURL string) error {
	u, err := url.Parse(strings.TrimSpace(redirectURL))
	if err != nil {
		return fmt.Errorf("redirect_url is not a valid URL: %w", err)
	}
	q := u.Query()

	if errParam := q.Get("error"); errParam != "" {
		// error_description may be present but does not contain secrets.
		desc := q.Get("error_description")
		return fmt.Errorf("authorization was denied by Kroger: %s %s", errParam, desc)
	}

	code := q.Get("code")
	gotState := q.Get("state")
	if code == "" {
		return errors.New("redirect_url has no authorization code; paste the full URL you were redirected to")
	}

	pending, err := c.store.LoadPending()
	if err != nil {
		return fmt.Errorf("load pending auth: %w", err)
	}
	if pending == nil {
		return errors.New("no authorization in progress; call start_auth first")
	}
	// Always clear the pending state once we attempt completion; it is single-use.
	defer func() { _ = c.store.DeletePending() }()

	if time.Since(pending.CreatedAt) > pendingTTL {
		return errors.New("authorization request expired; call start_auth again")
	}
	if gotState == "" || gotState != pending.State {
		c.logger.Warn("authorization state mismatch; rejecting (possible CSRF)")
		return errors.New("state mismatch; authorization rejected for safety, call start_auth again")
	}

	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.httpClient)
	tok, err := c.userOAuth.Exchange(ctx, code, oauth2.VerifierOption(pending.Verifier))
	if err != nil {
		return fmt.Errorf("token exchange failed: %w", redactOAuthErr(err))
	}
	if err := c.store.SaveToken(tok); err != nil {
		return fmt.Errorf("store token: %w", err)
	}
	c.logger.Info("authorization complete; user token stored")
	return nil
}

// AuthState describes the current user-token status without exposing secrets.
type AuthState struct {
	Authenticated   bool   `json:"authenticated"`
	HasRefreshToken bool   `json:"has_refresh_token"`
	Expiry          string `json:"expiry,omitempty"`
	Note            string `json:"note,omitempty"`
}

// AuthStatus reports whether a usable user token (or a refresh token) exists.
func (c *Client) AuthStatus() (AuthState, error) {
	tok, err := c.store.LoadToken()
	if err != nil {
		return AuthState{}, err
	}
	if tok == nil {
		return AuthState{Authenticated: false, Note: "no user token; run start_auth"}, nil
	}
	st := AuthState{
		Authenticated:   tok.Valid(),
		HasRefreshToken: tok.RefreshToken != "",
	}
	if !tok.Expiry.IsZero() {
		st.Expiry = tok.Expiry.UTC().Format(time.RFC3339)
	}
	switch {
	case st.Authenticated:
		st.Note = "user token valid"
	case st.HasRefreshToken:
		st.Note = "access token expired; will refresh automatically on next cart call"
	default:
		st.Note = "token expired and no refresh token; run start_auth again"
	}
	return st, nil
}

// userClient returns an *http.Client that injects the user bearer token,
// refreshing via the refresh token and persisting any refreshed token. Returns
// ErrNotAuthenticated when no token is stored.
func (c *Client) userClient(ctx context.Context) (*http.Client, error) {
	tok, err := c.store.LoadToken()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, ErrNotAuthenticated
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, c.httpClient)
	base := c.userOAuth.TokenSource(ctx, tok)
	src := &persistingTokenSource{base: base, store: c.store, last: tok.AccessToken, logger: c.logger}
	return oauth2.NewClient(ctx, src), nil
}

// persistingTokenSource wraps an oauth2.TokenSource and writes the token back to
// the store whenever it changes (i.e. after a refresh).
type persistingTokenSource struct {
	base   oauth2.TokenSource
	store  *tokenstore.Store
	last   string
	logger *slog.Logger
}

func (p *persistingTokenSource) Token() (*oauth2.Token, error) {
	tok, err := p.base.Token()
	if err != nil {
		// A failed refresh means the user must re-authorize.
		return nil, fmt.Errorf("%w (refresh failed: %v)", ErrNotAuthenticated, redactOAuthErr(err))
	}
	if tok.AccessToken != p.last {
		if serr := p.store.SaveToken(tok); serr != nil {
			p.logger.Warn("failed to persist refreshed token", "err", serr)
		} else {
			p.last = tok.AccessToken
			p.logger.Info("user token refreshed and persisted")
		}
	}
	return tok, nil
}

// --- helpers ---

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// redactOAuthErr strips any chance of echoing a full request URL (which could
// carry a code) from oauth2 retrieve errors, keeping only status + body, which
// Kroger returns as a JSON error object containing no secrets.
func redactOAuthErr(err error) error {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		body := strings.TrimSpace(string(re.Body))
		if len(body) > 512 {
			body = body[:512]
		}
		return fmt.Errorf("oauth error (status %d): %s", re.Response.StatusCode, body)
	}
	return err
}

// drainAndClose fully reads then closes a response body so the connection can be
// reused, ignoring errors.
func drainAndClose(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, body)
	_ = body.Close()
}
