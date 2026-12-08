package oauth

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/giantswarm/mcp-oauth/handler"
	"github.com/giantswarm/mcp-oauth/oauthconfig"
)

// NewHandler initialises the mcp-oauth Handler from settings, as
// [SettingsFromEnv] returns them, through oauthconfig.Setup. protectedPaths
// are the URL paths of the MCP endpoints: each becomes a protected resource of
// its own (RFC 9728), identified by the issuer plus the path, which clients
// such as muster name as the RFC 8707 resource and the ID-JAG resource claim.
// It returns the handler and a cleanup function that must be called on
// shutdown to drain the server and close the storage backend.
func NewHandler(ctx context.Context, settings oauthconfig.Settings, protectedPaths []string, logger *slog.Logger) (*handler.Handler, func(), error) {
	settings.ProtectedPaths = protectedPaths
	settings.Logger = logger
	runtime, cleanup, err := oauthconfig.Setup(settings)
	if err != nil {
		return nil, nil, fmt.Errorf("oauth: %w", err)
	}
	return runtime.Handler, func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		if err := cleanup(shutdownCtx); err != nil {
			logger.Warn("OAuth server shutdown failed", "error", err)
		}
	}, nil
}

// shutdownTimeout bounds the OAuth server's drain on shutdown.
const shutdownTimeout = 10 * time.Second
