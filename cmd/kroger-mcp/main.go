// Command kroger-mcp is a stdio Model Context Protocol server that wraps the
// Kroger public developer API: search products, look up stores, and add items to
// the user's Kroger cart. Checkout is completed by the user in the Kroger app.
//
// CRITICAL: this is a stdio MCP server. stdout carries the JSON-RPC protocol, so
// nothing here may print to stdout. All logging goes to stderr.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"

	"github.com/datariot/kroger-mcp/internal/kroger"
	"github.com/datariot/kroger-mcp/internal/kroger/tokenstore"
	"github.com/datariot/kroger-mcp/internal/mcptools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const version = "0.1.0"

func main() {
	// Logger writes ONLY to stderr — stdout is reserved for the MCP protocol.
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if err := run(logger); err != nil {
		logger.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	clientID := os.Getenv("KROGER_CLIENT_ID")
	clientSecret := os.Getenv("KROGER_CLIENT_SECRET")
	redirectURI := os.Getenv("KROGER_REDIRECT_URI")

	if clientID == "" || clientSecret == "" {
		return fmt.Errorf("KROGER_CLIENT_ID and KROGER_CLIENT_SECRET must be set (see .env.example)")
	}

	store, err := tokenstore.New(os.Getenv("KROGER_TOKEN_PATH"))
	if err != nil {
		return fmt.Errorf("init token store: %w", err)
	}
	logger.Info("token store ready", "dir", store.Dir())

	// KROGER_API_BASE_URL selects the Kroger environment. Defaults to production
	// (https://api.kroger.com). Apps registered in Kroger's Certification
	// Environment must set this to https://api-ce.kroger.com — credentials from
	// one environment are rejected by the other.
	baseURL := os.Getenv("KROGER_API_BASE_URL")
	if baseURL != "" {
		logger.Info("using non-default Kroger API base", "base_url", baseURL)
	}

	client := kroger.New(kroger.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURI:  redirectURI,
		BaseURL:      baseURL,
		Logger:       logger,
	}, store)

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "kroger-mcp",
		Version: version,
	}, nil)
	mcptools.Register(server, client)

	// Shut down cleanly on Ctrl-C / SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	logger.Info("kroger-mcp server starting on stdio", "version", version)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
		return fmt.Errorf("server stopped: %w", err)
	}
	return nil
}
